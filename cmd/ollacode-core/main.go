// Command ollacode-core is the temporary bridge between the JavaScript UI and Go.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/qqqqdh/ollacode/internal/codenav"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/core"
	"github.com/qqqqdh/ollacode/internal/mcp"
)

var version = "dev" // set by scripts/build-core.mjs

func main() {
	if len(os.Args) > 1 { // the built-in MCP servers
		name := os.Args[1]
		if serve := map[string]func(root string) error{"code-nav": serveCodeNav, "duo-mcp": serveDuo}[name]; serve != nil {
			options := flag.NewFlagSet(name, flag.ExitOnError)
			root := options.String("root", ".", "작업 폴더")
			_ = options.Parse(os.Args[2:])
			if err := serve(*root); err != nil {
				fmt.Fprintln(os.Stderr, name+":", err)
				os.Exit(1)
			}
			return
		}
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

func serveCodeNav(root string) error { return codenav.Serve(os.Stdin, os.Stdout, root) }

func serveDuo(root string) error {
	home, err := config.UserHome()
	if err != nil {
		return err
	}
	return mcp.ServeDuo(context.Background(), home, root, os.Stdin, os.Stdout)
}
