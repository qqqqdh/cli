package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qqqqdh/ollacode/internal/codenav"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/mcp"
	"github.com/qqqqdh/ollacode/internal/proc"
	"github.com/qqqqdh/ollacode/internal/service"
)

func detached(ctx context.Context, h config.Home, dir string, args []string) bool {
	var err error
	switch args[0] {
	case "code-nav", "duo-mcp":
		if args[0] == "duo-mcp" && len(args) == 1 {
			args = []string{"duo-mcp", "--root", dir}
		}
		if args[0] == "duo-mcp" && len(args) == 3 && args[1] == "--root" && filepath.IsLocal(args[2]) {
			args[2] = filepath.Join(dir, args[2])
		}
		if len(args) != 3 || args[1] != "--root" || !filepath.IsAbs(args[2]) {
			err = errors.New("잘못된 MCP 경로")
		} else if args[0] == "code-nav" {
			err = codenav.Serve(os.Stdin, os.Stdout, args[2])
		} else {
			err = mcp.ServeDuo(ctx, h, args[2], os.Stdin, os.Stdout)
		}
	case "queue-worker":
		if len(args) != 2 {
			err = errors.New("작업 ID 누락")
		} else {
			_, err = (service.Queue{Home: h, Dir: dir}).Work(ctx, args[1])
		}
	case "service-worker", "service-login":
		if args[0] == "service-login" {
			if len(args) != 3 || !filepath.IsAbs(args[1]) {
				err = errors.New("시작 경로 오류")
				break
			}
			dir = args[1]
			key, e := config.ProjectKey(dir)
			if e != nil || key != args[2] {
				err = errors.New("시작 경로 변경 감지")
				break
			}
		}
		loaded, e := h.Load(dir, false)
		if e != nil {
			err = e
			break
		}
		s := service.Server{Home: h, Dir: dir, Models: config.WorkerModels(loaded.Config), Launch: proc.StartServiceWorker}
		s.Limit, err = configuredBudget(loaded.Config)
		if err != nil {
			break
		}
		if args[0] == "service-worker" {
			err = s.Serve(ctx)
		} else {
			_, err = s.Command(ctx, "start")
		}
	default:
		return false
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return true
}

func (m *chat) service(ctx context.Context, name, arg string) (string, error) {
	h, dir := m.media.home, m.media.dir
	models := config.WorkerModels(m.ext.cfg)
	if name == "queue" {
		return (service.Queue{Home: h, Dir: dir, Models: models, Limit: m.usage.limit, Launch: proc.StartQueueWorker}).Command(arg)
	}
	return (service.Server{Home: h, Dir: dir, Models: models, Limit: m.usage.limit, Launch: proc.StartServiceWorker}).Command(ctx, strings.TrimSpace(arg))
}
func configuredBudget(cfg *jscompat.Value) (int64, error) {
	b := cfg.Get("taskTokenBudget")
	switch b.Kind() {
	case jscompat.Null:
		return 0, nil
	case jscompat.String:
		return config.ParseBudget(b.Text())
	default:
		return config.ParseBudget(string(b.Bytes()))
	}
}
