// Command ollacode-queue-preview exercises the native queue and service entry points
// without replacing the installed CLI or changing the JS bridge.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/proc"
	"github.com/qqqqdh/ollacode/internal/service"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("queue 또는 service 명령을 입력하세요.")
	}
	switch args[0] {
	case "queue", "queue-worker", "service", "service-worker", "service-login":
	default:
		return errors.New("queue 또는 service 명령을 입력하세요.")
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
