package hooks

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/its-aryansingh/amase/internal/policy"
)

func FuzzInvariants(f *testing.F) {
	seeds := [][]byte{
		[]byte("\xef\xbb\xbf# Project standing constraints\r\n\r\n[[rule]] # frozen path rule\r\nid = \"frozen-paths\"\r\ntext = \"Never edit submission/ or \\\"code/\\\" directly.\"\r\n\r\n[[rule]]\nid = 'stdlib-only'\ntext = 'Keep go.mod stdlib + toolgate only # verified.'\n"),
		[]byte("[[rule]]\nid = \"no-frozen\"\ntext = \"Never edit submission/ or code/.\"\n\n[[rule]]\nid = \"no-trailers\"\ntext = \"Never add AI trailers to git commits.\"\n"),
		[]byte("# only comments\n\n"),
		[]byte(""),
		[]byte("[[rule]]\nid = \"escapes\"\ntext = \"\\b\\f\\n\\r\\t\\\"\\\\\\u0041\\U0001F600\"\n"),
		[]byte("[[rule]]\nid = \"a\"\ntext = \"\xff\""),
		[]byte("[rule]\nid = \"a\"\ntext = \"b\"\n"),
		[]byte("[[rules]]\nid = \"a\"\ntext = \"b\"\n"),
		[]byte("id = \"a\"\n[[rule]]\nid = \"a\"\ntext = \"b\"\n"),
		[]byte("[[rule]]\nid = \"a\"\nseverity = \"high\"\ntext = \"b\"\n"),
		[]byte("[[rule]]\nid = \"a\"\nid = \"b\"\ntext = \"c\"\n"),
		[]byte("[[rule]]\nid = \"a\"\n"),
		[]byte("[[rule]]\ntext = \"b\"\n"),
		[]byte("[[rule]]\nid = \"a\"\ntext = \"   \"\n"),
		[]byte("[[rule]]\nid = \"a\"\ntext = \"one\"\n[[rule]]\nid = \"a\"\ntext = \"two\"\n"),
		[]byte("[[rule]]\nid = 42\ntext = \"b\"\n"),
		[]byte("[[rule]]\nid = \"a\ntext = \"b\"\n"),
		[]byte("[[rule]]\nid = \"a\" extra\ntext = \"b\"\n"),
		[]byte("[[rule]]\nid = \"a\"\ntext = \"\\q\"\n"),
		[]byte("[[rule]]\nid = \"a\"\ntext = \"\\uD800\"\n"),
		[]byte("[[rule]]\nid = '''a'''\ntext = \"b\"\n"),
		[]byte("[[rule]]\nid = \"\"\"a\"\"\"\ntext = \"b\"\n"),
		[]byte("[[rule]]\nid = \"a\\nb\"\ntext = \"ok\"\n"),
		[]byte("[[rule]]\nid = \"big\"\ntext = \"" + strings.Repeat("word ", 200) + "\"\n"),
		append([]byte("[[rule]]\nid = \"huge\"\ntext = \""), append(bytes.Repeat([]byte("a"), maxInvariantsBytes), []byte("\"\n")...)...),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	root := f.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".amase"), 0o755); err != nil {
		f.Fatalf("mkdir .amase: %v", err)
	}
	invPath := filepath.Join(root, InvariantsRelPath)

	f.Fuzz(func(t *testing.T, data []byte) {
		rules, parseErr := ParseInvariants(data)
		var pin1 Pin
		var buildErr1 error
		if parseErr == nil {
			seen := make(map[string]struct{}, len(rules))
			for _, r := range rules {
				if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.Text) == "" {
					t.Fatalf("ParseInvariants accepted blank id/text: %+v", r)
				}
				if strings.ContainsAny(r.ID, "\r\n") {
					t.Fatalf("ParseInvariants accepted multiline id: %q", r.ID)
				}
				if _, dup := seen[r.ID]; dup {
					t.Fatalf("ParseInvariants accepted duplicate id: %q", r.ID)
				}
				seen[r.ID] = struct{}{}
			}
			var pin2 Pin
			var buildErr2 error
			pin1, buildErr1 = BuildPin(rules)
			pin2, buildErr2 = BuildPin(rules)
			if (buildErr1 == nil) != (buildErr2 == nil) || (buildErr1 == nil && pin1 != pin2) {
				t.Fatalf("BuildPin not deterministic: (%+v, %v) vs (%+v, %v)", pin1, buildErr1, pin2, buildErr2)
			}
			if buildErr1 == nil {
				assertValidPin(t, rules, pin1)
			}
		}

		// Also exercise BuildPin directly on arbitrary strings derived from data.
		s := string(data)
		rawID := s[:min(len(s), 16)]
		direct := []Rule{{ID: rawID, Text: s}}
		bp1, bErr1 := BuildPin(direct)
		bp2, bErr2 := BuildPin(direct)
		if (bErr1 == nil) != (bErr2 == nil) || (bErr1 == nil && bp1 != bp2) {
			t.Fatalf("direct BuildPin not deterministic: (%+v, %v) vs (%+v, %v)", bp1, bErr1, bp2, bErr2)
		}
		if bErr1 == nil {
			assertValidPin(t, direct, bp1)
		}

		if err := os.WriteFile(invPath, data, 0o600); err != nil {
			t.Fatalf("write invariants.toml: %v", err)
		}
		lp, loadErr := LoadPin(root)
		if len(data) > maxInvariantsBytes {
			if loadErr == nil {
				t.Fatalf("LoadPin accepted %d-byte file over cap %d", len(data), maxInvariantsBytes)
			}
		} else {
			wantOK := parseErr == nil && buildErr1 == nil
			if (loadErr == nil) != wantOK {
				t.Fatalf("LoadPin error mismatch: loadErr=%v parseErr=%v buildErr=%v", loadErr, parseErr, buildErr1)
			}
			if loadErr == nil && lp != pin1 {
				t.Fatalf("LoadPin = %+v, want %+v", lp, pin1)
			}
		}

		var callbackErr error
		pinner := NewPinner(func(_ Binding, err error) { callbackErr = err })
		p, ok := pinner(Binding{Session: "ses_fuzz", Workspace: policy.Workspace{Root: root}})
		switch {
		case loadErr != nil:
			if ok || p != (Pin{}) || callbackErr == nil {
				t.Fatalf("NewPinner must fail open on error: ok=%v pin=%+v cbErr=%v", ok, p, callbackErr)
			}
		case lp.Context == "":
			if ok || p != (Pin{}) || callbackErr != nil {
				t.Fatalf("NewPinner empty mismatch: ok=%v pin=%+v cbErr=%v", ok, p, callbackErr)
			}
		default:
			if !ok || p != lp || callbackErr != nil {
				t.Fatalf("NewPinner pin mismatch: ok=%v pin=%+v want=%+v cbErr=%v", ok, p, lp, callbackErr)
			}
		}
	})
}

func assertValidPin(t *testing.T, rules []Rule, pin Pin) {
	t.Helper()
	if len(rules) == 0 {
		if pin != (Pin{}) {
			t.Fatalf("empty rules produced non-zero Pin: %+v", pin)
		}
		return
	}
	if pin.TokensEst < 1 || pin.TokensEst > MaxPinTokens {
		t.Fatalf("TokensEst = %d, want 1..%d", pin.TokensEst, MaxPinTokens)
	}
	if len(pin.BundleSHA256) != 12 {
		t.Fatalf("BundleSHA256 = %q, want 12 hex chars", pin.BundleSHA256)
	}
	wantPrefix := "AMASE-PIN v1 sha256:" + pin.BundleSHA256 + "\n"
	if !strings.HasPrefix(pin.Context, wantPrefix) {
		t.Fatalf("Context = %q, missing prefix %q", pin.Context, wantPrefix)
	}
	if got := EstimateTokens(pin.Context); got != pin.TokensEst {
		t.Fatalf("EstimateTokens = %d, TokensEst = %d", got, pin.TokensEst)
	}
}
