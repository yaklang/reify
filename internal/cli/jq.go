package cli

import (
	"context"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/itchyny/gojq"
)

const maxJQOutputItems = 200_000

// Register hex with the parser/compiler rather than rewriting the user's
// filter: field names, quoted strings, function arguments and pipes stay jq.
func compileJQ(expr string) (func(context.Context, any) ([]any, error), error) {
	query, err := gojq.Parse(expr)
	if err != nil {
		if positioned, ok := err.(interface{ Token() (string, int) }); ok {
			token, offset := positioned.Token()
			return nil, fmt.Errorf("jq: %v at offset %d (token %q)", err, offset, token)
		}
		return nil, fmt.Errorf("jq: %w", err)
	}
	code, err := gojq.Compile(query, gojq.WithFunction("hex", 0, 1, jqHex))
	if err != nil {
		return nil, fmt.Errorf("jq: %w", err)
	}
	return func(ctx context.Context, input any) ([]any, error) {
		if ctx == nil {
			ctx = context.Background()
		}
		iter := code.RunWithContext(ctx, input)
		var result []any
		for value, ok := iter.Next(); ok; value, ok = iter.Next() {
			if err, ok := value.(error); ok {
				return nil, fmt.Errorf("jq: %w", err)
			}
			if len(result) >= maxJQOutputItems {
				return nil, fmt.Errorf("jq: output exceeded safety limit of %d items", maxJQOutputItems)
			}
			result = append(result, value)
		}
		return result, nil
	}, nil
}

// splitJQExpressions splits a --jq-lines expression on top-level commas so
// ".xrefs|length, .coverage" evaluates as two expressions. Commas inside
// strings, arrays, objects and parentheses stay part of one expression.
func splitJQExpressions(expression string) []string {
	var parts []string
	depth, start := 0, 0
	inString := false
	for index := 0; index < len(expression); index++ {
		char := expression[index]
		if inString {
			if char == '\\' && index+1 < len(expression) {
				index++
			} else if char == '"' {
				inString = false
			}
			continue
		}
		switch char {
		case '"':
			inString = true
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(expression[start:index]))
				start = index + 1
			}
		}
	}
	parts = append(parts, strings.TrimSpace(expression[start:]))
	return parts
}

func jqHex(input any, args []any) any {
	if len(args) == 1 {
		input = args[0]
	}
	switch n := input.(type) {
	case int:
		return fmt.Sprintf("%#x", n)
	case *big.Int:
		return fmt.Sprintf("%#x", n)
	case string:
		// --hex already rendered the value. Keep it unchanged so hex() and
		// --hex compose instead of failing on the string form.
		if strings.HasPrefix(n, "0x") || strings.HasPrefix(n, "0X") {
			if _, err := strconv.ParseUint(n[2:], 16, 64); err == nil {
				return n
			}
		}
		return fmt.Errorf("hex expects an integer or a 0x-prefixed string, got string %q", n)
	default:
		return fmt.Errorf("hex expects an integer, got %T", input)
	}
}
