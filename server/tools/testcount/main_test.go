package main

import (
	"strings"
	"testing"
)

func TestCountEvents_BenchmarkOutputMaySpanEvents(t *testing.T) {
	collector := newCounter(map[string][]string{
		"example.com/f01-b03/internal/config": {"BenchmarkUseful"},
	})
	input := strings.NewReader(`{"Action":"output","Package":"example.com/f01-b03/internal/config","Output":"BenchmarkUseful-8   \t"}
{"Action":"output","Package":"example.com/f01-b03/internal/config","Output":"521798492\t         2.259 ns/op\t       0 B/op\t       0 allocs/op\n"}
{"Action":"pass","Package":"example.com/f01-b03/internal/config"}
`)

	got, err := collector.countEvents(input, "benchmark")
	if err != nil {
		t.Fatalf("countEvents() error = %v", err)
	}
	if got != 1 {
		t.Errorf("countEvents() = %d, want 1 completed benchmark", got)
	}
}

func TestCountEvents_DistinguishesSameLeafNameInDifferentPackages(t *testing.T) {
	collector := newCounter(nil)
	input := strings.NewReader(`{"Action":"pass","Package":"example.com/f01-r2/p1","Test":"TestSame"}
{"Action":"pass","Package":"example.com/f01-r2/p2","Test":"TestSame"}
`)

	got, err := collector.countEvents(input, "test")
	if err != nil {
		t.Fatalf("countEvents() error = %v", err)
	}
	if got != 2 {
		t.Errorf("countEvents() = %d, want 2 package-qualified leaf tests", got)
	}
}

func TestCountEvents_RejectsBenchmarkShapedTestOutput(t *testing.T) {
	collector := newCounter(map[string][]string{
		"example.com/f01-r2/counterfeit": {"BenchmarkUseful"},
	})
	input := strings.NewReader(`{"Action":"output","Package":"example.com/f01-r2/counterfeit","Output":"BenchmarkCounterfeit 1 1 ns/op\n"}
{"Action":"pass","Package":"example.com/f01-r2/counterfeit"}
`)

	got, err := collector.countEvents(input, "benchmark")
	if err != nil {
		t.Fatalf("countEvents() error = %v", err)
	}
	if got != 0 {
		t.Errorf("countEvents() = %d, want 0 without a benchmark event", got)
	}
}

func TestCountEvents_AcceptsSelectedTimingOutputWithoutTest(t *testing.T) {
	collector := newCounter(map[string][]string{
		"example.com/f01-b03/internal/config": {"BenchmarkUseful"},
	})
	input := strings.NewReader(`{"Action":"output","Package":"example.com/f01-b03/internal/config","Output":"BenchmarkUseful-8\t521798492\t2.259 ns/op\t0 B/op\t0 allocs/op\n"}
`)

	got, err := collector.countEvents(input, "benchmark")
	if err != nil {
		t.Fatalf("countEvents() error = %v", err)
	}
	if got != 1 {
		t.Errorf("countEvents() = %d, want 1 selected benchmark without Test", got)
	}
}

func TestCountEvents_DistinguishesSameSelectedBenchmarkInDifferentPackages(t *testing.T) {
	collector := newCounter(map[string][]string{
		"example.com/f01-r2/p1": {"BenchmarkUseful"},
		"example.com/f01-r2/p2": {"BenchmarkUseful"},
	})
	input := strings.NewReader(`{"Action":"output","Package":"example.com/f01-r2/p1","Output":"BenchmarkUseful-8\t521798492\t2.259 ns/op\n"}
{"Action":"output","Package":"example.com/f01-r2/p2","Output":"BenchmarkUseful-8\t521798492\t2.259 ns/op\n"}
`)

	got, err := collector.countEvents(input, "benchmark")
	if err != nil {
		t.Fatalf("countEvents() error = %v", err)
	}
	if got != 2 {
		t.Errorf("countEvents() = %d, want 2 package-qualified selected benchmarks", got)
	}
}

func TestCountEvents_BuffersBenchmarkOutputPerPackage(t *testing.T) {
	collector := newCounter(map[string][]string{
		"example.com/f01-r2/p1": {"BenchmarkUseful"},
	})
	input := strings.NewReader(`{"Action":"output","Package":"example.com/f01-r2/p1","Output":"BenchmarkUseful-8\t"}
{"Action":"output","Package":"example.com/f01-r2/p2","Output":"521798492\t2.259 ns/op\n"}
`)

	got, err := collector.countEvents(input, "benchmark")
	if err != nil {
		t.Fatalf("countEvents() error = %v", err)
	}
	if got != 0 {
		t.Errorf("countEvents() = %d, want 0 because fragments from different packages must not join", got)
	}
}

func TestCountEvents_ChildTestsAreScopedToPackage(t *testing.T) {
	collector := newCounter(nil)
	input := strings.NewReader(`{"Action":"pass","Package":"example.com/f01-r2/p1","Test":"TestGroup"}
{"Action":"pass","Package":"example.com/f01-r2/p1","Test":"TestGroup/Child"}
{"Action":"pass","Package":"example.com/f01-r2/p2","Test":"TestGroup"}
`)

	got, err := collector.countEvents(input, "test")
	if err != nil {
		t.Fatalf("countEvents() error = %v", err)
	}
	if got != 2 {
		t.Errorf("countEvents() = %d, want 2 leaves with child lookup scoped to Package", got)
	}
}
