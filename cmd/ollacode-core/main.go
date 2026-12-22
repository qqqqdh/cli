// Command ollacode-core is the temporary bridge between the JavaScript UI and Go.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/qqqqdh/ollacode/internal/core"
)

var version = "dev" // set by scripts/build-core.mjs

func main() {
	show := flag.Bool("version", false, "버전 출력")
	test := flag.Bool("test-tools", false, "시험용 승인 도구 사용")
	ttl := flag.Duration("plan-ttl", 0, "계획 유효 시간 (시험용)")
	flag.Parse()
	if *show {
		fmt.Println(version)
		return
	}
	if err := core.Serve(context.Background(), os.Stdin, os.Stdout, core.Options{Version: version, TestTools: *test, PlanTTL: *ttl}); err != nil {
		fmt.Fprintln(os.Stderr, "ollacode-core:", err)
		os.Exit(1)
	}
}
