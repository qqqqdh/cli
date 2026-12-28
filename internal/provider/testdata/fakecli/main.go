// Command fakecli stands in for codex, claude and agy. It logs its arguments and input
// and answers from FAKE_CASE (one request) or FAKE_LIVE (question "#n" gets answer n).
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func record(v any) {
	f, err := os.OpenFile(os.Getenv("FAKE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_ = json.NewEncoder(f).Encode(v)
}

// hang tells the test that everything before the pause was printed. With FAKE_LOCK the report
// is a folder, which like a file under a lasting lock cannot be unlinked.
func hang() {
	report := os.Getenv("FAKE_LOG") + ".hang"
	if os.Getenv("FAKE_LOCK") != "" {
		_ = os.Mkdir(report, 0o700)
	} else {
		_ = os.WriteFile(report, nil, 0o600)
	}
	time.Sleep(time.Minute)
}

var number = regexp.MustCompile(`#(\d+)`)

func main() {
	args := os.Args[1:]
	dir, _ := os.Getwd()
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	record(map[string]any{"name": name, "args": args, "dir": filepath.Base(dir), "child": os.Getenv("OLLACODE_DUO_CHILD")})
	switch {
	case slices.Contains(args, "--help"):
		fmt.Print(os.Getenv("FAKE_HELP"))
		return
	case len(args) > 1 && args[0] == "mcp":
		fmt.Print(os.Getenv("FAKE_MCP"))
		return
	}
	if file := os.Getenv("FAKE_PID"); file != "" { // only the call itself, not the checks before it
		_ = os.WriteFile(file, []byte(strconv.Itoa(os.Getpid())), 0o600)
	}
	in := bufio.NewReader(os.Stdin)
	if live := os.Getenv("FAKE_LIVE"); live != "" {
		var answers [][]string
		if err := json.Unmarshal([]byte(live), &answers); err != nil {
			os.Exit(99)
		}
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			record(json.RawMessage(line))
			switch {
			case strings.Contains(line, `"method":"initialize"`):
				fmt.Println(`{"id":1,"result":{}}`)
			case strings.Contains(line, `"thread/start"`):
				fmt.Println(`{"id":2,"result":{"thread":{"id":"thread-1"}}}`)
			}
			m := number.FindAllStringSubmatch(line, -1)
			if m == nil {
				continue
			}
			n, _ := strconv.Atoi(m[len(m)-1][1])
			play(answers[n])
		}
	}
	var c struct {
		Stdout []string
		Stderr string
		Exit   int
		Hang   bool
	}
	if err := json.Unmarshal([]byte(os.Getenv("FAKE_CASE")), &c); err != nil {
		os.Exit(99)
	}
	if name == "agy" {
		line, _ := in.ReadString('\n')
		record(line)
	} else {
		var all strings.Builder
		_, _ = in.WriteTo(&all)
		record(all.String())
	}
	play(c.Stdout)
	fmt.Fprint(os.Stderr, c.Stderr)
	if c.Hang {
		hang()
	}
	if name == "agy" && c.Exit == 0 && len(c.Stdout) > 0 {
		_, _ = in.ReadString('\n') // like agy, stay until the input is closed
	}
	os.Exit(c.Exit)
}

func play(lines []string) {
	for _, line := range lines {
		switch {
		case line == "@hang":
			hang()
		case strings.HasPrefix(line, "@exit "):
			fmt.Fprint(os.Stderr, line[6:])
			os.Exit(3)
		default:
			fmt.Println(line)
		}
	}
}
