package main

import "testing"

func TestFetchPort(t *testing.T) {
	for _, port := range []int{512, 1719, 5060, 6666, 6697, 10080} {
		if fetchPort(port) {
			t.Errorf("blocked port %d accepted", port)
		}
	}
	for _, port := range []int{1024, 6664, 10081, 55000} {
		if !fetchPort(port) {
			t.Errorf("permitted port %d rejected", port)
		}
	}
}

func TestAllowedDifferences(t *testing.T) {
	match := func(name, text string) row { return row{"name": name, "results": []any{row{"text": text}}} }
	a, b := match("glob {.,x}./*", "../case"), match("glob {.,x}./*", "No files matched")
	if !allowed(a, b) || allowed(b, a) || allowed(a, match("read", "No files matched")) {
		t.Fatal("baseline exception too broad or missing")
	}
}
