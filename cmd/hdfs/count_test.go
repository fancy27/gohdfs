package main

import (
	"testing"
)

func TestFormatQuota_NormalQuota(t *testing.T) {
	tests := []struct {
		quota int
		want  string
	}{
		{0, "0"},
		{1, "1"},
		{100, "100"},
		{1000, "1000"},
		{100000, "100000"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := formatQuota(tt.quota)
			if got != tt.want {
				t.Errorf("formatQuota(%d) = %q, want %q", tt.quota, got, tt.want)
			}
		})
	}
}

func TestFormatQuota_Unlimited(t *testing.T) {
	tests := []struct {
		quota int
		want  string
	}{
		{-1, "none"},
		{-100, "none"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := formatQuota(tt.quota)
			if got != tt.want {
				t.Errorf("formatQuota(%d) = %q, want %q", tt.quota, got, tt.want)
			}
		})
	}
}

func TestFormatQuota_LargeQuota(t *testing.T) {
	got := formatQuota(9223372036854775807) // math.MaxInt64
	want := "9223372036854775807"
	if got != want {
		t.Errorf("formatQuota(MaxInt64) = %q, want %q", got, want)
	}
}
