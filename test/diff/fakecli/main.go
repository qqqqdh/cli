// Command fakecli stands in for codex, claude and agy and replays cli-fixtures.json.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"time"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--replay" {
		if err := replay(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if slices.Contains(os.Args, "--help") {
		fmt.Print(os.Getenv("FAKE_HELP"))
		return
	}
	var c struct {
		Stdout []string
		Stderr string
		Exit   int
		Hang   bool
	}
	if err := json.Unmarshal([]byte(os.Getenv("FAKE_CASE")), &c); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	bufio.NewReader(os.Stdin).ReadString('\n')
	for _, line := range c.Stdout {
		fmt.Println(line)
	}
	fmt.Fprint(os.Stderr, c.Stderr)
	if c.Hang {
		time.Sleep(time.Minute)
	}
	os.Exit(c.Exit)
}
