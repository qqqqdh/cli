package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestScenarioFixtures(t *testing.T) {
	for platform, want := range map[string]int{"windows": 462, "linux": 454, "darwin": 454} {
		cases, err := scenarios(".", platform)
		if err != nil || len(cases) != want {
			t.Fatal(platform, len(cases), err)
		}
		changed, policies := 0, 0
		for _, s := range cases {
			if s.Extra {
				policies++
				if len(s.Answers) != 9 {
					t.Fatal(s.Name)
				}
			}
			if len(s.change) > 0 {
				changed++
				dir := t.TempDir()
				for _, ops := range [][]fileOp{s.setup, s.change} {
					if err := prepare(dir, ops); err != nil {
						t.Fatal(err)
					}
				}
				b, err := os.ReadFile(filepath.Join(dir, "a.txt"))
				if err != nil || string(b) != "other" {
					t.Fatal(err, string(b))
				}
			}
			if !json.Valid(s.Calls) {
				t.Fatal(s.Name)
			}
		}
		if changed != 2 || policies != 72 {
			t.Fatal(changed, policies)
		}
	}
}
