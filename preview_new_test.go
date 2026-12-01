package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

type countingPreviewFake struct {
	previewFake
	assignmentsCalls int
	quizzesCalls     int
}

func (f *countingPreviewFake) Assignments(ctx context.Context, courseIDs []int) ([]Item, error) {
	f.assignmentsCalls++
	return f.previewFake.Assignments(ctx, courseIDs)
}

func (f *countingPreviewFake) Quizzes(ctx context.Context, courseIDs []int) ([]Item, error) {
	f.quizzesCalls++
	return f.previewFake.Quizzes(ctx, courseIDs)
}

func TestPreviewNewItemsNoCourses(t *testing.T) {
	loc := tokyo(t)
	now := testNow()
	p := &countingPreviewFake{}
	cfg := &Config{MoodleURL: "https://hope.example", Location: loc}
	var out bytes.Buffer
	if err := previewNewItems(context.Background(), &out, cfg, p, 5, now); err != nil {
		t.Fatalf("previewNewItems: %v", err)
	}
	if p.assignmentsCalls != 0 {
		t.Errorf("Assignments called %d times, want 0", p.assignmentsCalls)
	}
	if p.quizzesCalls != 0 {
		t.Errorf("Quizzes called %d times, want 0", p.quizzesCalls)
	}
	got := strings.TrimSpace(out.String())
	if got == "" || !strings.Contains(got, "コース") {
		t.Errorf("出力に「コース」を含む案内文が無い:\n%s", out.String())
	}
}
