// Command ollacode-queue-preview exercises the native queue, service, update and validation entry points
// without replacing the installed CLI or changing the JS bridge.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/proc"
	"github.com/qqqqdh/ollacode/internal/service"
	"github.com/qqqqdh/ollacode/internal/team/verify"
	"github.com/qqqqdh/ollacode/internal/update"
)

var errFailed = errors.New("검증 실패")
var errUsage = errors.New("queue, service, update check --base-version <버전>, verify --node <Node.js 절대 경로> <파일> 또는 isolate <파일> 명령을 입력하세요.")

func validation(args []string) error {
	var check verify.Check
	switch {
	case args[0] == "isolate" && len(args) == 2:
		check = verify.Isolated
	case args[0] == "verify" && len(args) == 4 && args[1] == "--node":
		check = verify.Node(args[2])
	default:
		return errUsage
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	result, err := check(ctx, dir, args[len(args)-1])
	if err != nil {
		return err
	}
	if !result.OK {
		fmt.Println("FAIL · " + result.Log)
		return errFailed
	}
	fmt.Println("PASS · " + result.Log)
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		if !errors.Is(err, errFailed) {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	switch args[0] {
	case "update":
		if len(args) != 4 || args[1] != "check" || args[2] != "--base-version" {
			return errUsage
		}
		home, err := config.UserHome()
		if err != nil {
			return err
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		version, err := update.Check(ctx, filepath.Join(home.Dir(), "updates"), args[3])
		if err != nil {
			return err
		}
		if version == "" {
			fmt.Println("최신 상태")
		} else {
			fmt.Println("업데이트 후보 " + version + " · 서명 검증 완료 · 미설치")
		}
		return nil
	case "verify", "isolate":
		return validation(args)
	case "queue", "queue-worker", "service", "service-worker", "service-login":
	default:
		return errUsage
	}
	home, err := config.UserHome()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if args[0] == "service-login" {
		if len(args) != 3 || !filepath.IsAbs(args[1]) {
			return errors.New("시작 경로 변경 감지")
		}
		key, err := config.ProjectKey(args[1])
		if err != nil || key != args[2] {
			return errors.New("시작 경로 변경 감지")
		}
		cwd = args[1]
		args = []string{"service", "start"}
	}
	q := service.Queue{Home: home, Dir: cwd, Launch: proc.StartQueueWorker, Notify: func(s string) { fmt.Fprintln(os.Stderr, s) }}
	if args[0] == "queue-worker" {
		if len(args) != 2 {
			return errors.New("작업 ID를 확인하세요.")
		}
		_, err = q.Work(context.Background(), args[1])
		return err
	}
	loaded, err := home.Load(cwd, false)
	if err != nil {
		return err
	}
	for _, warning := range loaded.Warnings {
		fmt.Fprintln(os.Stderr, warning)
	}
	q.Models = config.WorkerModels(loaded.Config)
	if b := loaded.Config.Get("taskTokenBudget"); b.Kind() != jscompat.Null {
		value := b.Text()
		if b.Kind() != jscompat.String {
			value = string(b.Bytes())
		}
		if q.Limit, err = config.ParseBudget(value); err != nil {
			return err
		}
	}
	input := strings.Join(args[1:], " ")
	var text string
	if args[0] == "queue" {
		text, err = q.Command(input)
	} else {
		server := service.Server{Home: home, Dir: cwd, Limit: q.Limit, Models: q.Models, Notify: q.Notify, Launch: proc.StartServiceWorker}
		if args[0] == "service-worker" {
			return server.Serve(context.Background())
		}
		text, err = server.Command(context.Background(), input)
	}
	if err == nil {
		fmt.Println(text)
	}
	return err
}
