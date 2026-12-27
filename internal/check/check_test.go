package check

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestBaseOf(t *testing.T) {
	cases := map[string]string{
		"ft:gpt-4.1-nano-2025-04-14:openai::BTz2REMH":         "gpt-4.1-nano-2025-04-14",
		"ft:gpt-4o-mini-2024-07-18:acme:support-v3:AbC123":    "gpt-4o-mini-2024-07-18",
		"ft:gpt-4.1-mini-2025-04-14:acme:x:Id1:ckpt-step-200": "gpt-4.1-mini-2025-04-14",
	}
	for id, want := range cases {
		got, ok := BaseOf(id)
		if !ok || got != want {
			t.Errorf("BaseOf(%q) = %q, %v; want %q", id, got, ok, want)
		}
	}
	for _, bad := range []string{"gpt-4o", "ft:", "ft::x:y", "ft:gpt-4o"} {
		if _, ok := BaseOf(bad); ok {
			t.Errorf("BaseOf(%q) should fail", bad)
		}
	}
}

func TestDefaultDeprecations(t *testing.T) {
	deps, err := DefaultDeprecations()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"gpt-4o-mini-2024-07-18":  "2027-01-14",
		"gpt-4.1-2025-04-14":      "2027-01-14",
		"gpt-4.1-mini-2025-04-14": "2027-01-14",
		"gpt-4o-2024-08-06":       "2027-01-14",
		"gpt-4.1-nano-2025-04-14": "2026-10-23",
		"gpt-3.5-turbo-0125":      "2026-10-23",
	}
	for m, d := range want {
		got, ok := deps[m]
		if !ok {
			t.Errorf("%s missing from snapshot", m)
			continue
		}
		if got.Shutdown.Format("2006-01-02") != d {
			t.Errorf("%s shutdown = %s, want %s", m, got.Shutdown.Format("2006-01-02"), d)
		}
	}
	if deps["gpt-4o-mini-2024-07-18"].Replacement != "gpt-6-luna" {
		t.Errorf("replacement for gpt-4o-mini-2024-07-18 = %q", deps["gpt-4o-mini-2024-07-18"].Replacement)
	}
}

func TestLoadDeprecationsBadDate(t *testing.T) {
	_, err := LoadDeprecations(strings.NewReader("model,shutdown_date,replacement,notice_date\nx,soon,y,z\n"))
	if err == nil {
		t.Fatal("expected error for bad date")
	}
}

func TestEvaluate(t *testing.T) {
	deps, _ := DefaultDeprecations()
	api := "2027-03-01"
	models := []Model{
		{ID: "gpt-6-luna"},
		{ID: "ft:gpt-4o-mini-2024-07-18:acme:triage:AAA111"},
		{ID: "ft:gpt-4.1-nano-2025-04-14:acme:old:BBB222"},
		{ID: "ft:gpt-4.1-mini-2025-04-14:acme:far:CCC333", ShutdownDate: &api},
		{ID: "ft:some-future-base:acme:x:DDD444"},
	}
	refs := []Ref{
		{ID: "ft:gpt-4o-mini-2024-07-18:acme:triage:AAA111", Path: "src/app.py", Line: 3},
		{ID: "ft:gpt-4.1-2025-04-14:acme:codeonly:EEE555", Path: "config/x.yaml", Line: 1},
	}
	fs := Evaluate(Input{Models: models, Refs: refs, Deps: deps, Today: day("2026-12-17"), WarnDays: 30})
	got := map[string]Finding{}
	for _, f := range fs {
		got[f.ID] = f
	}
	if len(fs) != 5 {
		t.Fatalf("want 5 findings (base models skipped), got %d: %+v", len(fs), fs)
	}
	f := got["ft:gpt-4o-mini-2024-07-18:acme:triage:AAA111"]
	if f.Status != StatusCritical || *f.DaysLeft != 28 || !f.InModels || len(f.Locations) != 1 {
		t.Errorf("triage: %+v", f)
	}
	if got["ft:gpt-4.1-nano-2025-04-14:acme:old:BBB222"].Status != StatusShutDown {
		t.Errorf("nano should be shut down: %+v", got["ft:gpt-4.1-nano-2025-04-14:acme:old:BBB222"])
	}
	far := got["ft:gpt-4.1-mini-2025-04-14:acme:far:CCC333"]
	if far.Status != StatusScheduled || far.DateFrom != "models.json" || far.Shutdown != api {
		t.Errorf("API date should win: %+v", far)
	}
	if got["ft:some-future-base:acme:x:DDD444"].Status != StatusNoDate {
		t.Errorf("unknown base should be no-date")
	}
	code := got["ft:gpt-4.1-2025-04-14:acme:codeonly:EEE555"]
	if code.InModels || code.Status != StatusCritical {
		t.Errorf("code-only ref: %+v", code)
	}
	if fs[0].Status != StatusShutDown {
		t.Errorf("worst first, got %s", fs[0].Status)
	}
	if !Failing(fs) {
		t.Error("Failing should be true")
	}
}

func TestShutdownDayIsShutDown(t *testing.T) {
	deps, _ := DefaultDeprecations()
	fs := Evaluate(Input{Models: []Model{{ID: "ft:gpt-4o-2024-08-06:a:b:c"}}, Deps: deps, Today: day("2027-01-14"), WarnDays: 30})
	if fs[0].Status != StatusShutDown || *fs[0].DaysLeft != 0 {
		t.Errorf("%+v", fs[0])
	}
}

func TestScanDirAndModels(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "node_modules"), 0o755)
	os.WriteFile(filepath.Join(dir, "a.py"), []byte("MODEL = \"ft:gpt-4o-mini-2024-07-18:acme:triage:AAA111\"\n# see ft: prefix docs\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "node_modules", "b.js"), []byte("ft:gpt-4o:x:y:z"), 0o644)
	os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{'f', 't', ':', 0, 1}, 0o644)
	refs, err := ScanDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].Line != 1 || refs[0].Path != "a.py" {
		t.Fatalf("refs = %+v", refs)
	}
	ms, err := LoadModels(strings.NewReader(`{"object":"list","data":[{"id":"ft:x:y::z","owned_by":"acme","shutdown_date":null}]}`))
	if err != nil || len(ms) != 1 || ms[0].ShutdownDate != nil {
		t.Fatalf("models = %+v, %v", ms, err)
	}
	files, err := LoadTrainingFiles(strings.NewReader(`{"data":[{"id":"file-1","purpose":"batch"},{"id":"file-2","purpose":"fine-tune","created_at":2},{"id":"file-3","purpose":"fine-tune-results","created_at":1}]}`))
	if err != nil || len(files) != 2 || files[0].ID != "file-3" {
		t.Fatalf("files = %+v, %v", files, err)
	}
}

func TestScanDirBase(t *testing.T) {
	deps, err := DefaultDeprecations()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := strings.Join([]string{
		`MODEL = "gpt-4o-mini"`,
		`model: openai/gpt-4.1`,
		`model: azure/gpt-4o`,
		`VOICE=tts-1`,
		`x = "ft:gpt-4o-2024-08-06:acme:router:X1"`,
		`see gpt-4o.md, gpt-4o-custom and gpt-6-luna`,
		`layer o3 is a name, "o3" is a model`,
		`We use claude-opus-4-5.`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	refs, err := ScanDirBase(dir, deps)
	if err != nil {
		t.Fatal(err)
	}
	want := []Ref{
		{"gpt-4o-mini", "a.txt", 1}, {"gpt-4.1", "a.txt", 2}, {"azure/gpt-4o", "a.txt", 3},
		{"tts-1", "a.txt", 4}, {"o3", "a.txt", 7}, {"claude-opus-4-5", "a.txt", 8},
	}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("refs = %+v\nwant  %+v", refs, want)
	}
	got := map[string]Finding{}
	for _, f := range Evaluate(Input{Refs: refs, Deps: deps, Today: day("2026-12-27"), WarnDays: 30}) {
		got[f.ID] = f
	}
	if f := got["tts-1"]; f.Status != StatusCritical || *f.DaysLeft != 10 {
		t.Errorf("tts-1: %+v", f)
	}
	if f := got["o3"]; f.Status != StatusShutDown {
		t.Errorf("o3: %+v", f)
	}
	if f := got["azure/gpt-4o"]; f.Status != StatusOther || f.Shutdown != "" {
		t.Errorf("azure must carry no OpenAI date: %+v", f)
	}
	if Failing([]Finding{got["azure/gpt-4o"]}) {
		t.Error("other-platform must not fail -ci")
	}
}
