package demo

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/go-vcs/gitproto/receivepack"
)

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return m
}

const wf = `name: ci
on:
  push:
    branches: [main]
jobs:
  build:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        go: ["1.26", "1.27"]
        os: [linux, darwin]
    steps:
      - run: go test ./...
  deploy:
    needs: build
    runs-on: ubuntu-latest
    steps:
      - run: echo ok
`

func TestWorkflowPlan(t *testing.T) {
	r := decode(t, Run(Workflow, wf, `{"event":"push","ref":"refs/heads/main"}`))
	if r["ok"] != true {
		t.Fatalf("not ok: %v", r)
	}
	o := r["output"].(map[string]any)
	jobs := o["plan"].(map[string]any)["jobs"].([]any)
	if len(jobs) != 5 { // 4 matrix combinations + deploy
		t.Fatalf("want 5 job instances, got %d", len(jobs))
	}
	if lv := o["levels"].([]any); len(lv) != 2 || len(lv[0].([]any)) != 4 {
		t.Fatalf("levels = %v", lv)
	}
	if m := o["match"].(map[string]any); m["matches"] != true {
		t.Fatalf("push to main should match: %v", m)
	}
	r = decode(t, Run(Workflow, wf, `{"event":"push","ref":"refs/heads/dev"}`))
	if m := r["output"].(map[string]any)["match"].(map[string]any); m["matches"] != false {
		t.Fatalf("push to dev must not match: %v", m)
	}
}

func TestWorkflowParseError(t *testing.T) {
	r := decode(t, Run(Workflow, "on: push\njobs:\n  a:\n    steps: [{}]\n", ""))
	if r["ok"] != false || r["error"] == "" {
		t.Fatalf("want a refusal: %v", r)
	}
	if r["output"] == nil {
		t.Fatalf("a parse error must carry its position: %v", r)
	}
	r = decode(t, Run(Workflow, "not: [valid", ""))
	if r["ok"] != false {
		t.Fatalf("broken YAML accepted: %v", r)
	}
}

func TestWorkflowBadOptions(t *testing.T) {
	for _, o := range []string{`{`, `{"nope":1}`, `[]`} {
		if r := decode(t, Run(Workflow, wf, o)); r["ok"] != false {
			t.Errorf("options %q accepted", o)
		}
	}
}

func TestExpression(t *testing.T) {
	r := decode(t, Run(Expression, "${{ contains(github.ref, 'main') && 2 > 1 }}", `{"github":{"ref":"refs/heads/main"}}`))
	if r["ok"] != true {
		t.Fatalf("%v", r)
	}
	o := r["output"].(map[string]any)
	if o["value"] != true || o["type"] != "boolean" {
		t.Fatalf("output = %v", o)
	}
	r = decode(t, Run(Expression, "format('{0}-{1}', 'a', 7)", ""))
	if o := r["output"].(map[string]any); o["text"] != "a-7" {
		t.Fatalf("output = %v", o)
	}
	for _, bad := range []struct{ src, ctx string }{{"1 &&", ""}, {"x", `[1]`}, {"x", `{`}} {
		if r := decode(t, Run(Expression, bad.src, bad.ctx)); r["ok"] != false {
			t.Errorf("%q / %q accepted", bad.src, bad.ctx)
		}
	}
}

func TestEncodeThenDecode(t *testing.T) {
	src := "command=ls-refs\nagent=git/2.50\n0001\nsymrefs\npeel\nref-prefix refs/heads/\n0000"
	e := decode(t, Run(Encode, src, ""))
	wire := e["output"].(map[string]any)["wire"].(string)
	if !strings.HasPrefix(wire, "0014command=ls-refs\n") || !strings.HasSuffix(wire, "0000") {
		t.Fatalf("wire = %q", wire)
	}
	d := decode(t, Run(PktLine, wire, ""))
	if d["ok"] != true {
		t.Fatalf("%v", d)
	}
	o := d["output"].(map[string]any)
	reqs := o["requests"].([]any)
	if len(reqs) != 1 {
		t.Fatalf("requests = %v", reqs)
	}
	q := reqs[0].(map[string]any)
	if q["command"] != "ls-refs" || q["error"] != nil {
		t.Fatalf("request = %v", q)
	}
	if p := q["parsed"].(map[string]any); p["Symrefs"] != true || p["Peel"] != true {
		t.Fatalf("parsed = %v", p)
	}
	if n := len(o["packets"].([]any)); n != 7 {
		t.Fatalf("packets = %d", n)
	}
}

func TestFetchRefusals(t *testing.T) {
	e := decode(t, Run(Encode, "command=fetch\n0001\nwant zz\n0000", ""))
	wire := e["output"].(map[string]any)["wire"].(string)
	d := decode(t, Run(PktLine, wire, ""))
	q := d["output"].(map[string]any)["requests"].([]any)[0].(map[string]any)
	if !strings.Contains(q["error"].(string), "invalid object id") {
		t.Fatalf("request = %v", q)
	}
	e = decode(t, Run(Encode, "command=fetch\n0001\nshallow "+strings.Repeat("0", 40)+"\n0000", ""))
	d = decode(t, Run(PktLine, e["output"].(map[string]any)["wire"].(string), ""))
	q = d["output"].(map[string]any)["requests"].([]any)[0].(map[string]any)
	if !strings.Contains(q["error"].(string), "unsupported fetch argument") {
		t.Fatalf("request = %v", q)
	}
}

func TestMalformedPktLine(t *testing.T) {
	for _, in := range []string{"zzzz", "0003", "fff1", "0010abc", "0014command=ls-refs\n0000"[:10]} {
		d := decode(t, Run(PktLine, in, ""))
		o := d["output"].(map[string]any)
		if o["packet_error"] == nil && len(o["requests"].([]any)) == 0 {
			t.Errorf("%q: nothing reported", in)
		}
	}
}

func TestInputBound(t *testing.T) {
	big := strings.Repeat("a", MaxInput+1)
	for _, n := range []string{Workflow, Expression, PktLine, Encode} {
		r := decode(t, Run(n, big, ""))
		if r["ok"] != false || !strings.Contains(r["error"].(string), "refused") {
			t.Errorf("%s: %v", n, r)
		}
	}
	if r := decode(t, Run(Workflow, "", big)); r["ok"] != false {
		t.Errorf("oversized options accepted")
	}
	if r := decode(t, Run("nope", "", "")); r["ok"] != false {
		t.Errorf("unknown demo accepted")
	}
}

func TestEmpty(t *testing.T) {
	for _, n := range []string{Workflow, Expression, PktLine, Encode} {
		_ = decode(t, Run(n, "", "")) // must return JSON, never panic
	}
}

func FuzzRun(f *testing.F) {
	f.Add(Workflow, wf, "{}")
	f.Add(Expression, "github.ref", `{"github":{}}`)
	f.Add(PktLine, "0014command=ls-refs\n0000", "")
	f.Fuzz(func(t *testing.T, name, in, opts string) {
		var m map[string]any
		if err := json.Unmarshal([]byte(Run(name, in, opts)), &m); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRefNames(t *testing.T) {
	r := decode(t, Run(RefNames, "refs/heads/main\nrefs/heads/Main\nrefs/heads/a..b\nrefs/heads/rel\nrefs/heads/REL/1\n", ""))
	refs := r["output"].(map[string]any)["refs"].([]any)
	if len(refs) != 5 {
		t.Fatalf("refs = %v", refs)
	}
	get := func(i int) map[string]any { return refs[i].(map[string]any) }
	if get(0)["valid"] != true || get(0)["collides_with"] == nil {
		t.Errorf("main/Main must collide: %v", get(0))
	}
	if get(2)["valid"] != false || get(2)["error"] == "" {
		t.Errorf("a..b must be refused: %v", get(2))
	}
	if get(3)["file_and_directory_with"] == nil {
		t.Errorf("rel and REL/1 are a file and a directory: %v", get(3))
	}
}

func TestReceivePack(t *testing.T) {
	z := strings.Repeat("0", 40)
	a := strings.Repeat("a", 40)
	in := z + " " + a + ` refs/heads/Fix\0report-status` + "\n" + z + " " + a + " refs/heads/fix\n0000"
	r := decode(t, Run(ReceivePack, in, ""))
	if r["ok"] != true {
		t.Fatalf("%v", r)
	}
	o := r["output"].(map[string]any)
	if len(o["commands"].([]any)) != 2 || o["fold_collision"] != true || o["wants_pack"] != true {
		t.Fatalf("output = %v", o)
	}
	bad := z + " " + a + ` refs/heads/a..b\0report-status` + "\n0000"
	if r := decode(t, Run(ReceivePack, bad, "")); r["ok"] != false {
		t.Fatalf("bad ref accepted: %v", r)
	}
	if r := decode(t, Run(ReceivePack, "0000", "")); r["ok"] != false {
		t.Fatalf("empty request accepted: %v", r)
	}
}

func errOf(t *testing.T, name, in, opts string) string {
	t.Helper()
	r := decode(t, Run(name, in, opts))
	if r["ok"] != false {
		t.Fatalf("%s %q %q accepted: %v", name, in, opts, r)
	}
	s, _ := r["error"].(string)
	return s
}

func TestUnencodableResult(t *testing.T) {
	old := marshal
	t.Cleanup(func() { marshal = old })
	marshal = func(any) ([]byte, error) { return nil, errors.New("boom") }
	if e := errOf(t, Expression, "1", ""); !strings.Contains(e, "internal") {
		t.Errorf("error = %q", e)
	}
}

func TestUnknownNameClipped(t *testing.T) {
	for _, c := range []struct {
		n    int
		clip bool
	}{{64, false}, {65, true}} {
		e := errOf(t, strings.Repeat("x", c.n), "", "")
		if got := strings.HasSuffix(e, `..."`); got != c.clip {
			t.Errorf("name of %d bytes: clipped=%v in %q", c.n, got, e)
		}
	}
}

func TestPlanRefusal(t *testing.T) {
	const cyc = "on: push\njobs:\n  a:\n    needs: b\n    runs-on: x\n    steps:\n      - run: a\n  b:\n    needs: a\n    runs-on: x\n    steps:\n      - run: a\n"
	if e := errOf(t, Workflow, cyc, ""); !strings.Contains(e, "cycle") {
		t.Fatalf("error = %q", e)
	}
	r := decode(t, Run(Workflow, cyc, ""))
	if r["output"] == nil {
		t.Errorf("the triggers read before the refusal are kept: %v", r)
	}
}

func TestContextErrors(t *testing.T) {
	if e := errOf(t, Expression, "x", `{`); !strings.HasPrefix(e, "contexts:") || strings.Contains(e, "want a JSON object") {
		t.Errorf("broken JSON: %q", e)
	}
	if e := errOf(t, Expression, "x", `[1]`); !strings.Contains(e, "want a JSON object") {
		t.Errorf("array: %q", e)
	}
}

func TestLongLineRefused(t *testing.T) {
	long := strings.Repeat("a", 70000)
	if e := errOf(t, Encode, long, ""); e == "" {
		t.Error("empty error")
	}
	if e := errOf(t, Encode, "ok\n"+long, ""); e == "" {
		t.Error("empty error")
	}
	if e := errOf(t, ReceivePack, long, ""); e == "" || strings.Contains(e, "empty request") {
		t.Error("empty error")
	}
}

func TestEmptyRequestMessage(t *testing.T) {
	if e := errOf(t, ReceivePack, "0000", ""); !strings.Contains(e, "empty request") {
		t.Errorf("flush alone: %q", e)
	}
}

func TestFoldCollisionRefusal(t *testing.T) {
	old := foldCollision
	t.Cleanup(func() { foldCollision = old })
	foldCollision = func(*receivepack.Request) (string, string, bool, error) {
		return "", "", false, errors.New("over budget")
	}
	z, a := strings.Repeat("0", 40), strings.Repeat("a", 40)
	if e := errOf(t, ReceivePack, z+" "+a+` refs/heads/x\0report-status`+"\n0000", ""); e != "over budget" {
		t.Errorf("error = %q", e)
	}
}
