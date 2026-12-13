package app

import (
	"testing"

	"github.com/object-1ve/GoLauncher/internal/model"
)

func TestDisplayIconIgnoresDataURI(t *testing.T) {
	dataURI := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUg=="
	cases := []struct {
		name string
		file model.FileInfo
		want string
	}{
		{"data uri exe", model.FileInfo{Type: "exe", Icon: dataURI}, "📦"},
		{"data uri directory", model.FileInfo{Type: "directory", Icon: dataURI}, "📁"},
		{"emoji fallback", model.FileInfo{Type: "exe", Icon: "🚀"}, "🚀"},
		{"empty fallback", model.FileInfo{Type: "txt"}, "📄"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := displayIcon(c.file); got != c.want {
				t.Errorf("displayIcon() = %q, want %q", got, c.want)
			}
		})
	}
}
