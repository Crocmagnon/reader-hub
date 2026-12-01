package importing

import (
	"errors"
	"testing"
)

func TestKindOf(t *testing.T) {
	tests := []struct {
		name string
		want Kind
		err  error
	}{
		{"a.acsm", ACSM, nil},
		{"Livre.EPUB", EPUB, nil},
		{"x.pdf", PDF, nil},
		{"x.epub.acsm", ACSM, nil},
		{"x.mobi", 0, ErrUnsupported},
		{"epub", 0, ErrUnsupported},
		{"", 0, ErrUnsupported},
	}
	for _, tt := range tests {
		got, err := KindOf(tt.name)
		if !errors.Is(err, tt.err) || got != tt.want {
			t.Errorf("KindOf(%q) = %v, %v; want %v, %v", tt.name, got, err, tt.want, tt.err)
		}
	}
}
