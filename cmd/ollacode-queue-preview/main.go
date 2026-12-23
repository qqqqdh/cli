// Command ollacode-queue-preview exercises the native queue entry points
// without replacing the installed CLI or changing the JS bridge.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	if len(args) == 0 || (args[0] != "queue" && args[0] != "queue-worker") {
		return errors.New("queue add 요청 | list | show ID | cancel ID | resume ID")
	}
	home, err := config.UserHome()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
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
	text, err := q.Command(strings.Join(args[1:], " "))
	if err == nil {
		fmt.Println(text)
	}
	return err
}
