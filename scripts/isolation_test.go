package main

import (
	"strings"
	"testing"
)

func TestIsolationResult(t *testing.T) {
	good := `PASS · {"uid":65534,"cwd":"/project","manifest":true,"git":false,"internal":[true],"writeError":"EROFS"}`
	if err := checkIsolation(good); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{"65534": "0", "EROFS": "EEXIST", "[true]": "[true,false]", "false": "true", "PASS": "FAIL", "project": "tmp"} {
		if checkIsolation(strings.Replace(good, from, to, 1)) == nil {
			t.Fatal(from)
		}
	}
}
