package report

import (
	"sort"
)

// FileReport summarizes transpilation metrics and diagnostics for a single PHP file.
type FileReport struct {
	Path                 string   `json:"path"`
	ParseErrors          []string `json:"parse_errors,omitempty"`
	UnsupportedNodes     []string `json:"unsupported_nodes,omitempty"`
	SecurityBlockedNodes []string `json:"security_blocked_nodes,omitempty"`
	FunctionsDefined     []string `json:"functions_defined,omitempty"`
	ClassesDefined       []string `json:"classes_defined,omitempty"`
	CallsObserved        []string `json:"calls_observed,omitempty"`
	EmittedBytes         int      `json:"emitted_bytes"`
}

// BundleReport aggregates transpilation coverage across an entire theme/plugin bundle.
type BundleReport struct {
	TotalFiles            int            `json:"total_files"`
	CleanFiles            int            `json:"clean_files"`
	FilesWithParseErr     int            `json:"files_with_parse_errors"`
	TotalEmittedBytes     int            `json:"total_emitted_bytes"`
	UnsupportedCounts     map[string]int `json:"unsupported_node_counts"`
	SecurityBlockedCounts map[string]int `json:"security_blocked_node_counts,omitempty"`
	TopExternalCalls      []CallCount    `json:"top_external_calls"`
	Files                 []FileReport   `json:"files"`
}

// CallCount records how frequently an external PHP/WP function is invoked across the bundle.
type CallCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Build aggregates per-file reports into a BundleReport.
func Build(files []FileReport) BundleReport {
	r := BundleReport{
		TotalFiles:            len(files),
		UnsupportedCounts:     make(map[string]int),
		SecurityBlockedCounts: make(map[string]int),
		Files:                 files,
	}
	callFreq := make(map[string]int)
	defined := make(map[string]bool)

	for _, f := range files {
		r.TotalEmittedBytes += f.EmittedBytes
		if len(f.ParseErrors) > 0 {
			r.FilesWithParseErr++
		} else if len(f.UnsupportedNodes) == 0 {
			r.CleanFiles++
		}
		for _, u := range f.UnsupportedNodes {
			r.UnsupportedCounts[u]++
		}
		for _, sb := range f.SecurityBlockedNodes {
			r.SecurityBlockedCounts[sb]++
		}
		for _, fn := range f.FunctionsDefined {
			defined[fn] = true
		}
		for _, c := range f.CallsObserved {
			callFreq[c]++
		}
	}

	var calls []CallCount
	for name, cnt := range callFreq {
		if !defined[name] {
			calls = append(calls, CallCount{Name: name, Count: cnt})
		}
	}
	sort.Slice(calls, func(i, j int) bool {
		if calls[i].Count != calls[j].Count {
			return calls[i].Count > calls[j].Count
		}
		return calls[i].Name < calls[j].Name
	})
	if len(calls) > 60 {
		calls = calls[:60]
	}
	r.TopExternalCalls = calls
	return r
}
