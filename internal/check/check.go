// Package check finds OpenAI fine-tuned model IDs (ft:...) in a saved model
// list and in source files, maps each one to its base model and reports when it
// stops working. It can also find base model IDs that are in the deprecations
// table. It never calls any API: it reads files you exported.
//
// Since 2026-12-15 the self-serve fine-tuning API is closed. Existing
// fine-tuned models keep serving inference until their base model shuts down,
// and they cannot be retrained. See
// https://developers.openai.com/api/docs/deprecations#update-to-openais-self-serve-fine-tuning
package check

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

//go:embed deprecations.csv
var defaultDeprecations []byte

// SnapshotDate is the day the embedded deprecations table was copied.
const SnapshotDate = "2026-12-27"

// Deprecation is one row of the provider's deprecations table.
type Deprecation struct {
	Model       string
	Shutdown    time.Time
	Replacement string
	Notice      string
}

// DefaultDeprecations returns the embedded snapshot.
func DefaultDeprecations() (map[string]Deprecation, error) {
	return LoadDeprecations(bytes.NewReader(defaultDeprecations))
}

// LoadDeprecations reads a CSV with columns model,shutdown_date,replacement,notice_date.
// Lines starting with # and the header row are skipped.
func LoadDeprecations(r io.Reader) (map[string]Deprecation, error) {
	var buf bytes.Buffer
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(strings.TrimSpace(line), "#") || strings.TrimSpace(line) == "" {
			continue
		}
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	cr := csv.NewReader(&buf)
	cr.FieldsPerRecord = 4
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("deprecations csv: %w", err)
	}
	out := make(map[string]Deprecation, len(rows))
	for i, row := range rows {
		if i == 0 && row[0] == "model" {
			continue
		}
		t, err := time.Parse("2006-01-02", strings.TrimSpace(row[1]))
		if err != nil {
			return nil, fmt.Errorf("deprecations csv row %d: bad date %q", i+1, row[1])
		}
		m := strings.TrimSpace(row[0])
		out[m] = Deprecation{Model: m, Shutdown: t, Replacement: strings.TrimSpace(row[2]), Notice: strings.TrimSpace(row[3])}
	}
	return out, nil
}

// BaseOf returns the base model of a fine-tuned model ID such as
// ft:gpt-4.1-mini-2025-04-14:my-org:support-v3:AbC123 (the field after "ft:").
func BaseOf(id string) (string, bool) {
	if !strings.HasPrefix(id, "ft:") {
		return "", false
	}
	parts := strings.Split(id, ":")
	if len(parts) < 3 || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

// Model is one entry of a saved GET /v1/models response.
type Model struct {
	ID           string  `json:"id"`
	OwnedBy      string  `json:"owned_by"`
	ShutdownDate *string `json:"shutdown_date"`
}

// LoadModels reads a saved GET /v1/models response ({"data":[...]}) or a bare array.
func LoadModels(r io.Reader) ([]Model, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '[' {
		var ms []Model
		if err := json.Unmarshal(raw, &ms); err != nil {
			return nil, fmt.Errorf("models json: %w", err)
		}
		return ms, nil
	}
	var wrap struct {
		Data []Model `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil, fmt.Errorf("models json: %w", err)
	}
	return wrap.Data, nil
}

// File is one entry of a saved GET /v1/files response.
type File struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	Purpose   string `json:"purpose"`
	Bytes     int64  `json:"bytes"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt *int64 `json:"expires_at"`
}

// LoadTrainingFiles reads a saved GET /v1/files response and keeps the files
// whose purpose is fine-tune or fine-tune-results.
func LoadTrainingFiles(r io.Reader) ([]File, error) {
	var wrap struct {
		Data []File `json:"data"`
	}
	if err := json.NewDecoder(r).Decode(&wrap); err != nil {
		return nil, fmt.Errorf("files json: %w", err)
	}
	var out []File
	for _, f := range wrap.Data {
		if f.Purpose == "fine-tune" || f.Purpose == "fine-tune-results" {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out, nil
}

// Ref is a place where a model ID appears in source.
type Ref struct {
	ID   string
	Path string
	Line int
}

var ftRe = regexp.MustCompile(`ft:[A-Za-z0-9][A-Za-z0-9._-]*(?::[A-Za-z0-9._-]*){2,}`)

var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, ".venv": true, "dist": true, "build": true, "bin": true}

const maxFileBytes = 2 << 20

// ScanDir walks root and returns every ft: model ID found in text files.
func ScanDir(root string) ([]Ref, error) {
	return scan(root, func(line string) []string {
		var ids []string
		for _, m := range ftRe.FindAllString(line, -1) {
			ids = append(ids, strings.TrimRight(m, ".:"))
		}
		return ids
	})
}

// ScanDirBase walks root and returns every base model ID that is in deps.
// IDs routed to a platform with its own calendar (azure/gpt-4o) keep the prefix.
func ScanDirBase(root string, deps map[string]Deprecation) ([]Ref, error) {
	return scan(root, func(line string) []string { return baseIDs(line, deps) })
}

var tokenRe = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9._:/-]*`)

// otherPlatforms are LiteLLM-style prefixes of platforms that set their own
// retirement dates, so the provider's table does not apply to them.
var otherPlatforms = map[string]bool{"azure": true, "azure_ai": true, "bedrock": true, "vertex_ai": true}

func baseIDs(line string, deps map[string]Deprecation) []string {
	var ids []string
	for _, loc := range tokenRe.FindAllStringIndex(line, -1) {
		tok := line[loc[0]:loc[1]]
		if ftRe.MatchString(tok) {
			continue
		}
		segs := strings.FieldsFunc(tok, func(r rune) bool { return r == '/' || r == ':' })
		for i, seg := range segs {
			seg = strings.TrimRight(seg, ".")
			if _, ok := deps[seg]; !ok {
				continue
			}
			// "o3" is also an ordinary word: only count it when quoted.
			if len(seg) < 4 && !(tok == seg && quoted(line, loc[0], loc[1])) {
				continue
			}
			if i > 0 && otherPlatforms[segs[0]] {
				seg = segs[0] + "/" + seg
			}
			ids = append(ids, seg)
		}
	}
	return ids
}

func quoted(line string, from, to int) bool {
	return from > 0 && to < len(line) && line[from-1] == line[to] && strings.IndexByte("\"'`", line[to]) >= 0
}

func scan(root string, find func(line string) []string) ([]Ref, error) {
	var refs []Ref
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxFileBytes {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		for i, line := range strings.Split(string(data), "\n") {
			for _, id := range find(line) {
				refs = append(refs, Ref{ID: id, Path: filepath.ToSlash(rel), Line: i + 1})
			}
		}
		return nil
	})
	return refs, err
}

// Status values, from worst to best.
const (
	StatusShutDown  = "shut-down"
	StatusCritical  = "critical"
	StatusScheduled = "scheduled"
	StatusNoDate    = "no-date"
	StatusUnparsed  = "unparsed"
	StatusOther     = "other-platform"
)

// Finding is the verdict for one model ID.
type Finding struct {
	ID          string   `json:"id"`
	Base        string   `json:"base,omitempty"`
	Status      string   `json:"status"`
	Shutdown    string   `json:"shutdown_date,omitempty"`
	DaysLeft    *int     `json:"days_left,omitempty"`
	DateFrom    string   `json:"date_from,omitempty"`
	Replacement string   `json:"replacement,omitempty"`
	InModels    bool     `json:"in_models"`
	Locations   []string `json:"locations,omitempty"`
}

// Input groups what Evaluate needs.
type Input struct {
	Models   []Model
	Refs     []Ref
	Deps     map[string]Deprecation
	Today    time.Time
	WarnDays int
}

// Evaluate merges model list and code references and rates each ID.
func Evaluate(in Input) []Finding {
	byID := map[string]*Finding{}
	apiDate := map[string]string{}
	get := func(id string) *Finding {
		if f, ok := byID[id]; ok {
			return f
		}
		f := &Finding{ID: id}
		byID[id] = f
		return f
	}
	for _, m := range in.Models {
		if !strings.HasPrefix(m.ID, "ft:") {
			continue
		}
		get(m.ID).InModels = true
		if m.ShutdownDate != nil && *m.ShutdownDate != "" {
			apiDate[m.ID] = *m.ShutdownDate
		}
	}
	for _, r := range in.Refs {
		f := get(r.ID)
		f.Locations = append(f.Locations, fmt.Sprintf("%s:%d", r.Path, r.Line))
	}
	today := time.Date(in.Today.Year(), in.Today.Month(), in.Today.Day(), 0, 0, 0, 0, time.UTC)
	out := make([]Finding, 0, len(byID))
	for _, f := range byID {
		if prefix, _, found := strings.Cut(f.ID, "/"); found && otherPlatforms[prefix] {
			f.Status = StatusOther
			out = append(out, *f)
			continue
		}
		base, ok := BaseOf(f.ID)
		if !strings.HasPrefix(f.ID, "ft:") {
			base, ok = f.ID, true
		}
		if !ok {
			f.Status = StatusUnparsed
			out = append(out, *f)
			continue
		}
		f.Base = base
		var shut time.Time
		if s, ok := apiDate[f.ID]; ok {
			if t, err := time.Parse("2006-01-02", s); err == nil {
				shut, f.DateFrom = t, "models.json"
			}
		}
		if d, ok := in.Deps[base]; ok {
			f.Replacement = d.Replacement
			if f.DateFrom == "" {
				shut, f.DateFrom = d.Shutdown, "deprecations table"
			}
		}
		if f.DateFrom == "" {
			f.Status = StatusNoDate
			out = append(out, *f)
			continue
		}
		f.Shutdown = shut.Format("2006-01-02")
		days := int(shut.Sub(today).Hours() / 24)
		f.DaysLeft = &days
		switch {
		case days <= 0:
			f.Status = StatusShutDown
		case days <= in.WarnDays:
			f.Status = StatusCritical
		default:
			f.Status = StatusScheduled
		}
		out = append(out, *f)
	}
	rank := map[string]int{StatusShutDown: 0, StatusCritical: 1, StatusScheduled: 2, StatusNoDate: 3, StatusUnparsed: 4, StatusOther: 5}
	sort.Slice(out, func(i, j int) bool {
		if rank[out[i].Status] != rank[out[j].Status] {
			return rank[out[i].Status] < rank[out[j].Status]
		}
		if out[i].Shutdown != out[j].Shutdown {
			return out[i].Shutdown < out[j].Shutdown
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Failing reports whether any finding is shut down or critical.
func Failing(fs []Finding) bool {
	for _, f := range fs {
		if f.Status == StatusShutDown || f.Status == StatusCritical {
			return true
		}
	}
	return false
}

// ErrNothing is returned when neither a model list nor a directory was given.
var ErrNothing = errors.New("nothing to check: pass -models and/or a directory")
