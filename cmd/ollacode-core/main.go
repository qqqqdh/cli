// Command ollacode-core is the temporary bridge between the JavaScript UI and Go.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/qqqqdh/ollacode/internal/codenav"
	"github.com/qqqqdh/ollacode/internal/core"
)

var version = "dev" // set by scripts/build-core.mjs

func main() {
	if len(os.Args) > 1 && os.Args[1] == "code-nav" { // the built-in MCP server for code search
		nav := flag.NewFlagSet("code-nav", flag.ExitOnError)
		root := nav.String("root", ".", "작업 폴더")
		_ = nav.Parse(os.Args[2:])
		if err := codenav.Serve(os.Stdin, os.Stdout, *root); err != nil {
			fmt.Fprintln(os.Stderr, "code-nav:", err)
			os.Exit(1)
		}
		return
	}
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
