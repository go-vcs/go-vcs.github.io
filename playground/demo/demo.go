// Package demo is the whole logic of the go-vcs playground. Every output is
// produced by a released go-vcs module (actions v0.1.1, gitproto v0.1.0); the
// page only renders what Run returns. It has no build constraint, so the host
// tests exercise exactly the code the wasm runs, and it reaches no network and
// no file: its only input is the string it is given.
package demo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/go-vcs/actions/expr"
	"github.com/go-vcs/actions/plan"
	"github.com/go-vcs/actions/workflow"
	"github.com/go-vcs/gitproto"
	"github.com/go-vcs/gitproto/pktline"
	"github.com/go-vcs/gitproto/receivepack"
)

// MaxInput bounds every input string: the entry point refuses beyond it before
// any parser runs. The parsers keep their own, tighter, bounds.
const MaxInput = 1 << 20

// Demo names accepted by Run.
const (
	Workflow    = "workflow"
	Expression  = "expression"
	PktLine     = "pktline"
	Encode      = "pktline-encode"
	RefNames    = "refnames"
	ReceivePack = "receivepack"
)

// Result is what Run returns, serialised as JSON.
type Result struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Output any    `json:"output,omitempty"`
}

// foldCollision asks the request; a test replaces it to reach the refusal a
// budget or deadline would give (the demo runs with default limits).
var foldCollision = func(r *receivepack.Request) (string, string, bool, error) { return r.FoldCollision() }

// marshal is json.Marshal, replaceable by a test.
var marshal = json.Marshal

// Run executes one demo. input is the pasted text, opts a JSON object of
// demo-specific options ("" for none). The result is always valid JSON.
func Run(name, input, opts string) string {
	res := run(name, input, opts)
	b, err := marshal(res)
	if err != nil { // not reached with today's demos: a seam so a test can reach it
		return `{"ok":false,"error":"internal: result not encodable"}`
	}
	return string(b)
}

func run(name, input, opts string) Result {
	if len(input) > MaxInput || len(opts) > MaxInput {
		return Result{Error: fmt.Sprintf("input refused: larger than %d bytes", MaxInput)}
	}
	var out any
	var err error
	switch name {
	case Workflow:
		out, err = runWorkflow(input, opts)
	case Expression:
		out, err = runExpression(input, opts)
	case PktLine:
		out, err = runPktLine(input)
	case Encode:
		out, err = runEncode(input)
	case RefNames:
		out, err = runRefNames(input)
	case ReceivePack:
		out, err = runReceivePack(input)
	default:
		err = fmt.Errorf("unknown demo %q", clip(name))
	}
	if err != nil {
		return Result{Error: err.Error(), Output: out}
	}
	return Result{OK: true, Output: out}
}

func clip(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

// ---- actions: workflow parser and planner ----

type workflowOpts struct {
	Event    string         `json:"event"`
	Ref      string         `json:"ref"`
	BaseRef  string         `json:"base_ref"`
	Action   string         `json:"action"`
	Files    []string       `json:"files"`
	Contexts map[string]any `json:"contexts"`
}

type trigger struct {
	Event    string   `json:"event"`
	Types    []string `json:"types,omitempty"`
	Branches []string `json:"branches,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	Crons    []string `json:"crons,omitempty"`
}

type workflowOut struct {
	Name     string      `json:"name"`
	Triggers []trigger   `json:"triggers"`
	Plan     *plan.Plan  `json:"plan,omitempty"`
	PlanText string      `json:"plan_text,omitempty"`
	Levels   [][]string  `json:"levels,omitempty"`
	Match    *matchOut   `json:"match,omitempty"`
	Parse    *parseError `json:"parse_error,omitempty"`
}

type matchOut struct {
	Event   string `json:"event"`
	Matches bool   `json:"matches"`
	Error   string `json:"error,omitempty"`
}

type parseError struct {
	Line int    `json:"line"`
	Col  int    `json:"col"`
	Msg  string `json:"msg"`
}

func decodeOpts(opts string, v any) error {
	if strings.TrimSpace(opts) == "" {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(opts))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("options: %w", err)
	}
	return nil
}

func runWorkflow(input, opts string) (any, error) {
	var o workflowOpts
	if err := decodeOpts(opts, &o); err != nil {
		return nil, err
	}
	w, err := workflow.Parse([]byte(input), workflow.DefaultLimits())
	if err != nil {
		var we *workflow.Error
		if errors.As(err, &we) {
			return workflowOut{Parse: &parseError{Line: we.Line, Col: we.Col, Msg: we.Msg}}, err
		}
		return nil, err
	}
	out := workflowOut{Name: w.Name}
	for _, ev := range w.OnOrder {
		t := trigger{Event: ev}
		if c := w.On[ev]; c != nil {
			t.Types, t.Branches, t.Tags, t.Paths, t.Crons = c.Types, c.Branches, c.Tags, c.Paths, c.Crons
		}
		out.Triggers = append(out.Triggers, t)
	}
	p, err := plan.Build(w, plan.Options{Contexts: o.Contexts})
	if err != nil {
		return out, err
	}
	out.Plan = p
	out.PlanText = p.String()
	for _, j := range p.Jobs {
		for len(out.Levels) <= j.Level {
			out.Levels = append(out.Levels, nil)
		}
		out.Levels[j.Level] = append(out.Levels[j.Level], j.Key)
	}
	if o.Event != "" {
		ev := plan.Event{Name: o.Event, Ref: o.Ref, BaseRef: o.BaseRef, Action: o.Action, Files: o.Files}
		ok, merr := p.MatchesIn(plan.NewEventMeter(ev, p), ev)
		m := &matchOut{Event: o.Event, Matches: ok}
		if merr != nil {
			m.Error = merr.Error()
		}
		out.Match = m
	}
	return out, nil
}

// ---- actions: expression evaluator ----

type exprOut struct {
	Value any    `json:"value"`
	Type  string `json:"type"`
	Text  string `json:"text"`
}

func runExpression(input, opts string) (any, error) {
	src := strings.TrimSpace(input)
	if s, ok := strings.CutPrefix(src, "${{"); ok {
		if s, ok = strings.CutSuffix(s, "}}"); ok {
			src = strings.TrimSpace(s)
		}
	}
	env := &expr.Env{Limits: expr.DefaultLimits()}
	if strings.TrimSpace(opts) != "" {
		c, err := expr.DecodeJSON([]byte(opts), env.Limits)
		if err != nil {
			return nil, fmt.Errorf("contexts: %w", err)
		}
		m, ok := c.(map[string]any)
		if !ok {
			return nil, errors.New("contexts: want a JSON object of context name to value")
		}
		env.Contexts = m
	}
	v, err := expr.Evaluate(src, env)
	if err != nil {
		return nil, err
	}
	return exprOut{Value: v, Type: typeName(v), Text: expr.ToString(v)}, nil
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64, int, int64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

// ---- gitproto: pkt-line and command requests ----

type packetOut struct {
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
	Len  int    `json:"len"`
}

type requestOut struct {
	Command string   `json:"command"`
	Agent   string   `json:"agent,omitempty"`
	Args    []string `json:"args,omitempty"`
	Parsed  any      `json:"parsed,omitempty"`
	Error   string   `json:"error,omitempty"`
}

type pktOut struct {
	Packets   []packetOut  `json:"packets"`
	PacketErr string       `json:"packet_error,omitempty"`
	Requests  []requestOut `json:"requests"`
	Truncated bool         `json:"truncated,omitempty"`
}

// maxShown bounds what is reported back, not what is parsed.
const maxShown = 2000

func runPktLine(input string) (any, error) {
	data := []byte(input)
	out := pktOut{Packets: []packetOut{}, Requests: []requestOut{}}

	// First pass: the raw framing, packet by packet.
	r := pktline.NewReader(bytes.NewReader(data))
	for {
		p, err := r.Read()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				out.PacketErr = err.Error()
			}
			break
		}
		if len(out.Packets) >= maxShown {
			out.Truncated = true
			break
		}
		po := packetOut{Kind: p.Kind.String(), Len: len(p.Data)}
		if p.Kind == pktline.Data {
			po.Text = strconv.Quote(string(pktline.Text(p.Data)))
		}
		out.Packets = append(out.Packets, po)
	}

	// Second pass: the same bytes as a sequence of protocol v2 command requests.
	r = pktline.NewReader(bytes.NewReader(data))
	for len(out.Requests) < 64 {
		req, err := gitproto.ParseRequest(r, gitproto.Limits{})
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			out.Requests = append(out.Requests, requestOut{Command: "(unparsable)", Error: err.Error()})
			break
		}
		ro := requestOut{Command: req.Command, Agent: req.Agent, Args: req.Args}
		switch req.Command {
		case "ls-refs":
			a, perr := gitproto.ParseLsRefs(req.Args, gitproto.Limits{})
			ro.Parsed = a
			if perr != nil {
				ro.Error = perr.Error()
			}
		case "fetch":
			a, perr := gitproto.ParseFetch(req.Args, gitproto.Limits{})
			ro.Parsed = a
			if perr != nil {
				ro.Error = perr.Error()
			}
		default:
			ro.Error = fmt.Sprintf("command %q is not served", clip(req.Command))
		}
		out.Requests = append(out.Requests, ro)
	}
	return out, nil
}

type encodeOut struct {
	Wire string `json:"wire"`
}

// runEncode frames each input line as one pkt-line with gitproto's Writer. The
// lines 0000, 0001 and 0002 stand for flush, delim and response-end.
func runEncode(input string) (any, error) {
	wire, err := frame(input)
	if err != nil {
		return nil, err
	}
	return encodeOut{Wire: wire}, nil
}

func frame(input string) (string, error) {
	var buf bytes.Buffer
	w := pktline.NewWriter(&buf)
	for _, line := range strings.Split(strings.TrimRight(input, "\n"), "\n") {
		var err error
		switch line {
		case "0000":
			err = w.Flush()
		case "0001":
			err = w.Delim()
		case "0002":
			err = w.ResponseEnd()
		default:
			err = w.Text(line)
		}
		if err != nil {
			return "", err
		}
	}
	return buf.String(), nil
}

// ---- gitproto/receivepack: ref names and push requests ----

type refOut struct {
	Ref       string   `json:"ref"`
	Valid     bool     `json:"valid"`
	Error     string   `json:"error,omitempty"`
	FoldKey   string   `json:"fold_key,omitempty"`
	Collision []string `json:"collides_with,omitempty"`
	Nested    []string `json:"file_and_directory_with,omitempty"`
}

type refsOut struct {
	Refs      []refOut `json:"refs"`
	Truncated bool     `json:"truncated,omitempty"`
}

// maxRefs bounds how many names are checked: FoldKey allocates per name.
const maxRefs = 2000

// runRefNames checks one ref name per line with receivepack.CheckRefName, folds
// the valid ones with receivepack.FoldKey as macOS and Windows file systems
// would, and reports the names that become one file or a file and a directory.
func runRefNames(input string) (any, error) {
	var out refsOut
	out.Refs = []refOut{}
	byKey := map[string][]int{}
	for _, line := range strings.Split(strings.TrimRight(input, "\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		if len(out.Refs) >= maxRefs {
			out.Truncated = true
			break
		}
		ro := refOut{Ref: line}
		if err := receivepack.CheckRefName(line); err != nil {
			ro.Error = err.Error()
		} else {
			ro.Valid = true
			ro.FoldKey = receivepack.FoldKey(line)
			byKey[ro.FoldKey] = append(byKey[ro.FoldKey], len(out.Refs))
		}
		out.Refs = append(out.Refs, ro)
	}
	for i := range out.Refs {
		a := &out.Refs[i]
		if !a.Valid {
			continue
		}
		for _, j := range byKey[a.FoldKey] {
			if j != i && out.Refs[j].Ref != a.Ref {
				a.Collision = append(a.Collision, out.Refs[j].Ref)
			}
		}
		for j := range out.Refs {
			b := &out.Refs[j]
			if j != i && b.Valid && strings.HasPrefix(b.FoldKey, a.FoldKey+"/") {
				a.Nested = append(a.Nested, b.Ref)
			}
		}
	}
	return out, nil
}

type commandOut struct {
	Old    string `json:"old"`
	New    string `json:"new"`
	Ref    string `json:"ref"`
	Action string `json:"action"`
}

type pushOut struct {
	Wire      string       `json:"wire"`
	Commands  []commandOut `json:"commands"`
	Caps      any          `json:"capabilities,omitempty"`
	Options   []string     `json:"push_options,omitempty"`
	WantsPack bool         `json:"wants_pack"`
	FoldA     string       `json:"fold_a,omitempty"`
	FoldB     string       `json:"fold_b,omitempty"`
	Collides  bool         `json:"fold_collision"`
}

// runReceivePack frames the readable lines (a literal \0 stands for the NUL
// that ends the first command and starts its capabilities), parses them with
// receivepack.Parse and asks Request.FoldCollision about the refs.
func runReceivePack(input string) (any, error) {
	framed, err := frame(strings.ReplaceAll(input, `\0`, "\x00"))
	if err != nil {
		return nil, err
	}
	out := pushOut{Wire: strconv.Quote(framed), Commands: []commandOut{}}
	req, err := receivepack.Parse(pktline.NewReader(strings.NewReader(framed)), receivepack.Limits{})
	if err != nil {
		if errors.Is(err, io.EOF) {
			return out, errors.New("an empty request: a lone flush-pkt, nothing to push")
		}
		return out, err
	}
	for _, c := range req.Commands {
		act := "update"
		switch {
		case c.Create():
			act = "create"
		case c.Delete():
			act = "delete"
		}
		out.Commands = append(out.Commands, commandOut{Old: c.Old, New: c.New, Ref: c.Ref, Action: act})
	}
	out.Caps, out.Options, out.WantsPack = req.Caps, req.PushOptions, req.WantsPack
	a, b, ok, ferr := foldCollision(req)
	if ferr != nil {
		return out, ferr
	}
	out.FoldA, out.FoldB, out.Collides = a, b, ok
	return out, nil
}
