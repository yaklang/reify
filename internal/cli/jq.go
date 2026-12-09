package cli

import (
	"fmt"
	"math/big"

	"github.com/itchyny/gojq"
)

// Register hex with the parser/compiler rather than rewriting the user's
// filter: field names, quoted strings, function arguments and pipes stay jq.
func compileJQ(expr string) (func(any) ([]any, error), error) {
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
	return func(input any) ([]any, error) {
		iter := code.Run(input)
		var result []any
		for value, ok := iter.Next(); ok; value, ok = iter.Next() {
			if err, ok := value.(error); ok {
				return nil, fmt.Errorf("jq: %w", err)
			}
			result = append(result, value)
		}
		return result, nil
	}, nil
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
	default:
		return fmt.Errorf("hex expects an integer, got %T", input)
	}
}
