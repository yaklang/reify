package native

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/lowir2ssa"
	"github.com/yaklang/yaklang/common/yak/reify/core/ssa2source/csource"
	"github.com/yaklang/yaklang/common/yak/reify/loader/arch/amd64"
	"github.com/yaklang/yaklang/common/yak/reify/loader/arch/arc"
	"github.com/yaklang/yaklang/common/yak/reify/loader/arch/arm"
	"github.com/yaklang/yaklang/common/yak/reify/loader/arch/arm64"
	"github.com/yaklang/yaklang/common/yak/reify/loader/arch/x86"
	"github.com/yaklang/yaklang/common/yak/reify/loader/arch/xtensa"
)

func TestWave5MultiArchDecodePrecision(t *testing.T) {
	assertCleanParse := func(t *testing.T, parser interface {
		Parse(context.Context, core.ParseRequest) (*core.ParseResult, error)
	}, target core.Target, code []byte, wants []string) string {
		t.Helper()
		rd, err := core.NewByteReader("sample", bytes.NewReader(code), int64(len(code)))
		if err != nil {
			t.Fatal(err)
		}
		rd, err = rd.WithOrder(core.LittleEndian)
		if err != nil {
			t.Fatal(err)
		}
		res, err := parser.Parse(context.Background(), core.ParseRequest{
			Target:       target,
			Address:      0x1000,
			Reader:       rd,
			WithAssembly: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range res.Diagnostics {
			switch d.Code {
			case "decode-error", "unsupported-instruction",
				"arc-unsupported-opcode", "arc-decode-error",
				"xtensa-unsupported-opcode", "xtensa-decode-error":
				t.Fatalf("unexpected diagnostic %+v (asm=%q)", d, res.Assembly)
			}
		}
		lower := strings.ToLower(res.Assembly)
		for _, w := range wants {
			if !strings.Contains(lower, strings.ToLower(w)) {
				t.Fatalf("missing %q in assembly:\n%s", w, res.Assembly)
			}
		}
		return res.Assembly
	}

	t.Run("arm_v8_crypto_crc_fp16_and_lifts", func(t *testing.T) {
		p := arm.Parser{}
		target := core.Target{OS: core.OSLinux, Architecture: core.ArchARM, Bits: 32, ByteOrder: core.LittleEndian, Mode: "arm"}
		for _, tc := range []struct {
			name string
			code []byte
			want []string
		}{
			{"sb", []byte{0x70, 0xf0, 0x7f, 0xf5}, []string{"sb"}},
			{"crc32w", []byte{0x42, 0x00, 0x41, 0xe1}, []string{"crc32w"}},
			{"vfmal_vec", []byte{0x91, 0x08, 0x20, 0xfc}, []string{"vfmal.f16"}},
			{"vfmsl_idx", []byte{0x7a, 0x08, 0x11, 0xfe}, []string{"vfmsl.f16"}},
			{"aese", []byte{0x02, 0x03, 0xb0, 0xf3}, []string{"aese.8"}},
			{"sha1c", []byte{0x44, 0x0c, 0x02, 0xf2}, []string{"sha1c.32"}},
			{"sha256h", []byte{0x44, 0x0c, 0x02, 0xf3}, []string{"sha256h.32"}},
			{"vmull_p64", []byte{0xa1, 0x0e, 0xe0, 0xf2}, []string{"vmull.p64"}},
			{"swpb", []byte{0x91, 0x00, 0x42, 0xe1}, nil},
			{"umaal", []byte{0x91, 0x02, 0x43, 0xe0}, nil},
			{"qadd", []byte{0x51, 0x00, 0x02, 0xe1}, nil},
			{"sadd16", []byte{0x11, 0x0f, 0x12, 0xe6}, nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				assertCleanParse(t, p, target, tc.code, tc.want)
			})
		}
	})

	t.Run("thumb2_neon_data_and_load_store", func(t *testing.T) {
		p := arm.Parser{}
		target := core.Target{OS: core.OSLinux, Architecture: core.ArchARM, Bits: 32, ByteOrder: core.LittleEndian, Mode: "thumb"}
		for _, tc := range []struct {
			name string
			code []byte
			want []string
		}{
			{"aesd", []byte{0xb0, 0xff, 0x42, 0x03}, []string{"aesd.8"}},
			{"sha1m", []byte{0x22, 0xef, 0x44, 0x0c}, []string{"sha1m.32"}},
			{"sha256su1", []byte{0x22, 0xff, 0x44, 0x0c}, []string{"sha256su1.32"}},
			{"vmull_p64", []byte{0xe0, 0xef, 0xa1, 0x0e}, []string{"vmull.p64"}},
			{"vld1_d1", []byte{0x64, 0xf9, 0x0f, 0x07}, []string{"vld1"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				assertCleanParse(t, p, target, tc.code, tc.want)
			})
		}
	})

	t.Run("arm64_sme2_fp8_and_luti", func(t *testing.T) {
		words := []uint32{
			0x4e801041, // luti2 v1.16b, {v2.16b}, v0[0]
			0x4e402041, // luti4 v1.16b, {v2.16b}, v0[0]
			0x0fc0001f, // fmlalb v31.8h, v0.16b, v0.b[0]
			0x4ff8081f, // fmlalt v31.8h, v0.16b, v0.b[15]
			0x2f07801f, // fmlallbb v31.4s, v0.16b, v7.b[0]
			0x6f47801f, // fmlalltt v31.4s, v0.16b, v7.b[0]
			0xc09b03d3, // SME2 luti4 {z19.b..z31.b}, zt0, {z30, z31}
			0xd65f03c0, // ret
		}
		var buf bytes.Buffer
		for _, w := range words {
			_ = binary.Write(&buf, binary.LittleEndian, w)
		}
		target := core.Target{Architecture: core.ArchARM64, Bits: 64, ByteOrder: core.LittleEndian}
		assertCleanParse(t, arm64.Parser{}, target, buf.Bytes(), []string{"luti2", "luti4", "fmlalb", "fmlalt", "fmlallbb", "fmlalltt"})
	})

	t.Run("x87_integer_arith", func(t *testing.T) {
		code := []byte{
			0xda, 0x20, // fisub [eax]
			0xda, 0x28, // fisubr [eax]
			0xda, 0x00, // fiadd [eax]
			0xda, 0x08, // fimul [eax]
			0xda, 0x30, // fidiv [eax]
			0xda, 0x10, // ficom [eax]
		}
		target := core.Target{OS: core.OSLinux, Architecture: core.Arch386, Bits: 32, ByteOrder: core.LittleEndian}
		assertCleanParse(t, x86.Parser{}, target, code, nil)
	})

	t.Run("arc_limm_bitscan_and_jump", func(t *testing.T) {
		target := core.Target{OS: core.OSLinux, Architecture: core.ArchARC, Bits: 32, ByteOrder: core.LittleEndian}
		assertCleanParse(t, arc.Parser{}, target, []byte{0x00, 0x16, 0x06, 0x70, 0x00, 0x00, 0xb0, 0xf9}, []string{"ld r6, [63920]"})
		assertCleanParse(t, arc.Parser{}, target, []byte{0x00, 0x1e, 0xc0, 0x71, 0x00, 0x00, 0xb0, 0xf9}, []string{"st r7, [63920]"})
		assertCleanParse(t, arc.Parser{}, target, []byte{0x2f, 0x28, 0x13, 0x00}, []string{"fls r0, r0"})
		assertCleanParse(t, arc.Parser{}, target, []byte{0x2f, 0x28, 0x13, 0x80}, []string{"fls.f r0, r0"})
		assertCleanParse(t, arc.Parser{}, target, []byte{0x2f, 0x28, 0x12, 0x00}, []string{"ffs r0, r0"})
		assertNoTrap(t, arc.Parser{}, target, []byte{0x20, 0x20, 0xc0, 0x00})
	})

	t.Run("xtensa_mac16_and_jx", func(t *testing.T) {
		target := core.Target{OS: core.OSLinux, Architecture: core.ArchXtensa, Bits: 32, ByteOrder: core.LittleEndian}
		assertCleanParse(t, xtensa.Parser{}, target, []byte{0x04, 0x01, 0x34}, []string{"mul.ad.ll"})
		assertCleanParse(t, xtensa.Parser{}, target, []byte{0x14, 0x00, 0x48}, []string{"mula.da.ll.ldinc"})
		assertNoTrap(t, xtensa.Parser{}, target, []byte{0xa0, 0x02, 0x00})
	})
}

func assertNoTrap(t *testing.T, parser interface {
	Parse(context.Context, core.ParseRequest) (*core.ParseResult, error)
}, target core.Target, code []byte) {
	t.Helper()
	rd, err := core.NewByteReader("jump", bytes.NewReader(code), int64(len(code)))
	if err != nil {
		t.Fatal(err)
	}
	rd, err = rd.WithOrder(core.LittleEndian)
	if err != nil {
		t.Fatal(err)
	}
	res, err := parser.Parse(context.Background(), core.ParseRequest{Target: target, Address: 0x1000, Reader: rd})
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range res.IR.Functions {
		for _, blk := range fn.Blocks {
			for _, ins := range blk.Instructions {
				if ins.Kind == core.OpTrap {
					t.Fatalf("unexpected OpTrap in IR: %+v", ins)
				}
			}
		}
	}
}

func TestWave5AMD64SSESourcePrecision(t *testing.T) {
	linux := core.Target{OS: core.OSLinux, Architecture: core.ArchAMD64, Bits: 64, ByteOrder: core.LittleEndian}
	render := func(t *testing.T, name string, code []byte) string {
		t.Helper()
		rd, err := core.NewByteReader(name, bytes.NewReader(code), int64(len(code)))
		if err != nil {
			t.Fatal(err)
		}
		rd, err = rd.WithOrder(core.LittleEndian)
		if err != nil {
			t.Fatal(err)
		}
		res, err := (amd64.Parser{}).Parse(context.Background(), core.ParseRequest{
			Target:  linux,
			Address: 0x1000,
			Reader:  rd,
		})
		if err != nil {
			t.Fatal(err)
		}
		res.IR.Functions[0].Name = name
		ssaRes, err := lowir2ssa.Convert(context.Background(), res.IR, lowir2ssa.WithMachineModel())
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if ssaRes.Program != nil {
				if ssaRes.Program.Cache != nil && !ssaRes.Program.Cache.IsClosed() {
					ssaRes.Program.Cache.CloseWithoutSave()
				}
				_ = ssaRes.Program.Close()
			}
		}()
		src, err := csource.RenderSSA(context.Background(), ssaRes.Program, nil, ssaRes.Machine)
		if err != nil {
			t.Fatal(err)
		}
		return src
	}

	// 1. SSE reg-to-reg movsd preserves upper 64-bit lane in v128 context.
	movsdVec := render(t, "vec_merge_sd", []byte{
		0x66, 0x48, 0x0f, 0x6e, 0xc7, // movq xmm0, rdi
		0x66, 0x0f, 0x70, 0xf8, 0x44, // pshufd xmm7, xmm0, 0x44
		0x66, 0x48, 0x0f, 0x6e, 0xc6, // movq xmm0, rsi
		0x66, 0x0f, 0x70, 0xf0, 0x44, // pshufd xmm6, xmm0, 0x44
		0x66, 0x44, 0x0f, 0x6f, 0xff, // movdqa xmm15, xmm7
		0x66, 0x44, 0x0f, 0xd3, 0xfe, // psrlq xmm15, xmm6
		0x66, 0x44, 0x0f, 0x70, 0xce, 0xee, // pshufd xmm9, xmm6, 0xee
		0x66, 0x0f, 0x6f, 0xf7, // movdqa xmm6, xmm7
		0x66, 0x41, 0x0f, 0xd3, 0xf1, // psrlq xmm6, xmm9
		0xf2, 0x41, 0x0f, 0x10, 0xf7, // movsd xmm6, xmm15
		0x66, 0x48, 0x0f, 0x7e, 0xf0, // movq rax, xmm6
		0xc3, // ret
	})
	if !strings.Contains(movsdVec, "__reify_v128_movsd(") {
		t.Fatalf("expected __reify_v128_movsd in C output:\n%s", movsdVec)
	}

	// 2. Narrow movsd [rdi], xmm0 on a v128 value extracts low 64 bits.
	narrowStore := render(t, "vec_store_low64", []byte{
		0x66, 0x48, 0x0f, 0x6e, 0xc6, // movq xmm0, rsi
		0x66, 0x0f, 0x70, 0xc0, 0x44, // pshufd xmm0, xmm0, 0x44
		0xf2, 0x0f, 0x11, 0x07, // movsd qword ptr [rdi], xmm0
		0xc3, // ret
	})
	if !strings.Contains(narrowStore, "__reify_v128_to_u64(") || strings.Contains(narrowStore, "__reify_v128_store(") {
		t.Fatalf("expected __reify_v128_to_u64 narrow store in C output:\n%s", narrowStore)
	}

	// 3. Pure scalar FP movsd remains scalar without phantom dst parameter.
	scalarSrc := render(t, "scalar_movsd_dst", []byte{
		0xf2, 0x0f, 0x10, 0xc8, // movsd xmm1, xmm0
		0xf2, 0x0f, 0x58, 0xc9, // addsd xmm1, xmm1
		0xf2, 0x0f, 0x10, 0xc1, // movsd xmm0, xmm1
		0xc3, // ret
	})
	if strings.Contains(scalarSrc, "p1") || strings.Contains(scalarSrc, "__reify_v128_movsd(") {
		t.Fatalf("unexpected phantom param or v128 merge in scalar FP output:\n%s", scalarSrc)
	}

	// 4. Demanded-bits analysis drops phantom parameter for overwritten subregister r8b.
	subregSrc := render(t, "subreg_overwrite", []byte{
		0x41, 0xb0, 0x01, // mov r8b, 1
		0x45, 0x0f, 0xb6, 0xc0, // movzx r8d, r8b
		0x48, 0x8d, 0x04, 0x37, // lea rax, [rdi + rsi]
		0x4c, 0x01, 0xc0, // add rax, r8
		0xc3, // ret
	})
	if strings.Contains(subregSrc, "p2") {
		t.Fatalf("unexpected phantom parameter p2 for overwritten r8b:\n%s", subregSrc)
	}
}
