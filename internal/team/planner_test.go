package team

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/provider"
)

const sample = `{"claude":{"task":" A ","after":["codex","codex"]},"codex":{"task":"B","after":[]},"antigravity":{"task":"C","after":[]}}`

func TestPlannerMatchesJS(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node unavailable")
	}
	const script = `
import {planTeam,waves,executePlan} from './src/planner.js';
let request;
const plan=await planTeam('목표','dir',async(name,r)=>{request=r;return {text:process.argv[1]}},null,{claude:'m'});
const jobs=await executePlan(plan,async(name,i)=>{if(i===1)throw Error('blocked');return name});
console.log(JSON.stringify({plan,waves:waves(plan),prompt:request.prompt,failed:jobs.map(j=>j.status==='rejected')}))`
	cmd := exec.Command("node", "--input-type=module", "-e", script, sample)
	cmd.Dir = "../.."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	var want struct {
		Plan   Plan
		Waves  [][]string
		Prompt string
		Failed []bool
	}
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatal(err)
	}
	p, err := PlanTeam(t.Context(), "목표", "dir", "m", func(_ context.Context, name string, r provider.Request) (provider.Result, error) {
		if name != "claude" || r.Dir != "dir" || r.Access != provider.Read || r.Model != "m" || r.Prompt != want.Prompt {
			t.Fatal(r)
		}
		return provider.Result{Text: "\x1b[32m```JSON\n" + sample + "\n```\x1b[0m"}, nil
	})
	if err != nil || !reflect.DeepEqual(p, want.Plan) {
		t.Fatal(p, err)
	}
	waves, err := p.Waves()
	if err != nil || !reflect.DeepEqual(waves, want.Waves) {
		t.Fatal(waves, err)
	}
	blocked := errors.New("blocked")
	jobs, err := ExecutePlan(t.Context(), p, func(_ context.Context, name string, i int) (string, error) {
		if name == "claude" || name != workers[i] {
			t.Errorf("unexpected worker %s %d", name, i)
		}
		if i == 1 {
			return "", blocked
		}
		return name, nil
	})
	if err != nil || len(jobs) != 3 {
		t.Fatal(jobs, err)
	}
	for i, j := range jobs {
		if errors.Is(j.Err, blocked) != want.Failed[i] {
			t.Fatal(jobs)
		}
	}
}

func TestInvalidPlans(t *testing.T) {
	for _, text := range []string{
		"{}",
		strings.Replace(sample, " A ", " ", 1),
		strings.Replace(sample, " A ", strings.Repeat("😀", 2001), 1),
		strings.Replace(sample, "[]", "null", 1),
		strings.Replace(sample, "[]", `["claude"]`, 1),
		strings.Replace(sample, "[]", `["other"]`, 1),
	} {
		if _, err := ParsePlan(text); err == nil {
			t.Error("invalid plan accepted")
		}
	}
}

func TestCancelledPlan(t *testing.T) {
	p, err := ParsePlan(sample)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	jobs, err := ExecutePlan(ctx, p, func(context.Context, string, int) (string, error) {
		t.Error("started after cancellation")
		return "", nil
	})
	if err != nil || len(jobs) != 3 {
		t.Fatal(jobs, err)
	}
	for _, job := range jobs {
		if !errors.Is(job.Err, context.Canceled) {
			t.Fatal(job)
		}
	}
}

func TestNoWaveBarrier(t *testing.T) {
	p, err := ParsePlan(sample)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ready := make(chan struct{})
	jobs, err := ExecutePlan(ctx, p, func(ctx context.Context, name string, i int) (string, error) {
		switch name {
		case "claude":
			close(ready)
		case "antigravity":
			select {
			case <-ready:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return name, nil
	})
	if err != nil || len(jobs) != 3 {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.Err != nil || j.Name != j.Patch {
			t.Fatal(j)
		}
	}
}
