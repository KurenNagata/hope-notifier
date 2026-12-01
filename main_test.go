package main

import "testing"

func TestValidatePreviewNew(t *testing.T) {
	tests := []struct {
		name      string
		specified bool
		n         int
		wantErr   bool
	}{
		{name: "not_specified_zero", specified: false, n: 0, wantErr: false},
		{name: "specified_one", specified: true, n: 1, wantErr: false},
		{name: "specified_five", specified: true, n: 5, wantErr: false},
		{name: "specified_zero", specified: true, n: 0, wantErr: true},
		{name: "specified_negative", specified: true, n: -3, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePreviewNew(tc.specified, tc.n)
			if tc.wantErr && err == nil {
				t.Errorf("validatePreviewNew(%v, %d) = nil, want error", tc.specified, tc.n)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("validatePreviewNew(%v, %d) = %v, want nil", tc.specified, tc.n, err)
			}
		})
	}
}
