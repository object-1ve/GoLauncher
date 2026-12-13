package fsx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustWrite(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func mustMkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

func TestToAbsPath(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, in string }{
		{"relative", "some/relative/path"},
		{"absolute", filepath.Join(wd, "x")},
		{"whitespace", "  " + filepath.Join(wd, "x") + "  "},
		{"nonexistent", filepath.Join(wd, "definitely-not-here-12345")},
	}
	for _, c := range cases {
		got, err := ToAbsPath(c.in)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", c.name, err)
		}
		if !filepath.IsAbs(got) {
			t.Errorf("%s: %q is not absolute", c.name, got)
		}
		if strings.HasPrefix(got, `\\?\`) {
			t.Errorf("%s: %q still has the \\\\?\\ prefix", c.name, got)
		}
	}
	empty, err := ToAbsPath("")
	if err != nil {
		t.Fatal(err)
	}
	if empty != wd && !strings.EqualFold(empty, wd) {
		t.Errorf("empty input: got %q want %q", empty, wd)
	}
}

func TestPathsExist(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	mustWrite(t, file, 1)
	missing := filepath.Join(dir, "missing.txt")

	got := PathsExist([]string{file, missing, dir})
	want := []bool{true, false, true}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("index %d = %v, want %v", i, got[i], want[i])
		}
	}
	if got := PathsExist(nil); len(got) != 0 {
		t.Errorf("nil input: got %v", got)
	}
}

func TestListDirectorySortingAndFields(t *testing.T) {
	dir := t.TempDir()
	mustMkdir(t, filepath.Join(dir, "zeta"))
	mustMkdir(t, filepath.Join(dir, "Alpha"))
	mustWrite(t, filepath.Join(dir, "b.TXT"), 7)
	mustWrite(t, filepath.Join(dir, "A.md"), 3)
	mustWrite(t, filepath.Join(dir, "plain"), 5)
	mustMkdir(t, filepath.Join(dir, "$RECYCLE.BIN"))

	// The cache key must use the same canonical path ListDirectory derives,
	// which can differ from t.TempDir() through 8.3 names on CI runners.
	cachedDir, err := ToAbsPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	cached := map[string]int64{filepath.Join(cachedDir, "zeta"): 4096}
	entries, err := ListDirectory(dir, cached)
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	byName := map[string]int{}
	for _, e := range entries {
		names = append(names, e.Name)
		byName[e.Name] = len(e.ID)
		if e.Icon != "" {
			t.Errorf("%s: Icon = %q, want empty", e.Name, e.Icon)
		}
		if e.ID == "" {
			t.Errorf("%s: empty ID", e.Name)
		}
		if e.Content != nil || e.Args != nil || e.Category != nil ||
			e.OpenCount != nil || e.LastOpened != nil || e.Notes != nil {
			t.Errorf("%s: nullable fields must stay nil", e.Name)
		}
		if e.IsPinned == nil || *e.IsPinned {
			t.Errorf("%s: IsPinned = %v, want false", e.Name, e.IsPinned)
		}
		if e.IsReparsePoint == nil {
			t.Errorf("%s: IsReparsePoint is nil", e.Name)
		}
		if e.ModifiedAt == nil {
			t.Errorf("%s: ModifiedAt is nil", e.Name)
		}
		if e.DisplayName != e.Name {
			t.Errorf("%s: DisplayName = %q", e.Name, e.DisplayName)
		}
	}
	if _, ok := byName["$RECYCLE.BIN"]; ok {
		t.Error("$RECYCLE.BIN was not skipped")
	}

	want := []string{"Alpha", "zeta", "A.md", "b.TXT", "plain"}
	if len(names) != len(want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("order = %v, want %v", names, want)
		}
	}

	get := func(name string) (typ string, size int64, calc bool) {
		for _, e := range entries {
			if e.Name == name {
				return e.Type, e.Size, *e.DirSizeCalculated
			}
		}
		t.Fatalf("entry %s not found", name)
		return "", 0, false
	}

	if typ, size, calc := get("zeta"); typ != "directory" || size != 4096 || !calc {
		t.Errorf("zeta = (%q,%d,%v), want (directory,4096,true)", typ, size, calc)
	}
	if typ, size, calc := get("Alpha"); typ != "directory" || size != 0 || calc {
		t.Errorf("Alpha = (%q,%d,%v), want (directory,0,false)", typ, size, calc)
	}
	if typ, size, calc := get("b.TXT"); typ != "TXT" || size != 7 || !calc {
		t.Errorf("b.TXT = (%q,%d,%v), want (TXT,7,true)", typ, size, calc)
	}
	if typ, size, calc := get("plain"); typ != "" || size != 5 || !calc {
		t.Errorf("plain = (%q,%d,%v), want (\"\",5,true)", typ, size, calc)
	}

	mustWrite(t, filepath.Join(dir, ".gitignore"), 1)
	dotEntries, err := ListDirectory(dir, cached)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range dotEntries {
		if e.Name == ".gitignore" {
			found = true
			if e.Type != "" {
				t.Errorf(".gitignore Type = %q, want empty", e.Type)
			}
		}
	}
	if !found {
		t.Error(".gitignore not listed")
	}
}

func TestListDirectoryNotADirectory(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f.txt")
	mustWrite(t, file, 1)

	abs, err := ToAbsPath(file)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ListDirectory(file, nil)
	if err == nil || err.Error() != "Not a directory: "+abs {
		t.Fatalf("err = %v, want %q", err, "Not a directory: "+abs)
	}
}

func TestDirSize(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "a"), 10)
	sub := filepath.Join(dir, "sub")
	mustMkdir(t, sub)
	mustWrite(t, filepath.Join(sub, "b"), 20)
	deeper := filepath.Join(sub, "deeper")
	mustMkdir(t, deeper)
	mustWrite(t, filepath.Join(deeper, "c"), 30)

	got, err := DirSize(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != 60 {
		t.Errorf("DirSize = %d, want 60", got)
	}

	file := filepath.Join(dir, "a")
	_, err = DirSize(file)
	if err == nil || err.Error() != "Not a directory: "+file {
		t.Fatalf("err = %v, want %q", err, "Not a directory: "+file)
	}
}

func TestCopyFileAndDirectory(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	mustMkdir(t, srcDir)
	mustWrite(t, filepath.Join(srcDir, "f.txt"), 4)
	mustMkdir(t, filepath.Join(srcDir, "nested"))
	mustWrite(t, filepath.Join(srcDir, "nested", "g.txt"), 6)

	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)

	if err := Copy(filepath.Join(srcDir, "f.txt"), dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "f.txt")); err != nil {
		t.Fatalf("copied file missing: %v", err)
	}

	if err := Copy(srcDir, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "src", "nested", "g.txt")); err != nil {
		t.Fatalf("copied tree missing: %v", err)
	}

	missing := filepath.Join(root, "nope")
	err := Copy(missing, dst)
	if err == nil || err.Error() != "Source path does not exist: "+missing {
		t.Fatalf("err = %v, want %q", err, "Source path does not exist: "+missing)
	}
}

func TestMoveFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a.txt")
	mustWrite(t, src, 3)
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)

	if err := Move(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "a.txt")); err != nil {
		t.Fatalf("moved file missing: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still present (err=%v)", err)
	}
}

func TestCreateFileAndFolder(t *testing.T) {
	dir := t.TempDir()

	f, err := CreateFile(dir, "new.txt")
	if err != nil {
		t.Fatal(err)
	}
	if f != filepath.Join(dir, "new.txt") {
		t.Errorf("path = %q", f)
	}
	if fi, err := os.Stat(f); err != nil || fi.IsDir() {
		t.Fatalf("created file: %v %v", fi, err)
	}
	if _, err := CreateFile(dir, "new.txt"); err == nil || err.Error() != "File already exists: "+f {
		t.Fatalf("err = %v, want %q", err, "File already exists: "+f)
	}

	d, err := CreateFolder(dir, "sub")
	if err != nil {
		t.Fatal(err)
	}
	if d != filepath.Join(dir, "sub") {
		t.Errorf("path = %q", d)
	}
	if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
		t.Fatalf("created folder: %v %v", fi, err)
	}
	if _, err := CreateFolder(dir, "sub"); err == nil || err.Error() != "Folder already exists: "+d {
		t.Fatalf("err = %v, want %q", err, "Folder already exists: "+d)
	}

	missingParent := filepath.Join(dir, "nope")
	if _, err := CreateFile(missingParent, "x"); err == nil ||
		err.Error() != "Parent directory does not exist: "+missingParent {
		t.Fatalf("err = %v", err)
	}
	if _, err := CreateFolder(missingParent, "x"); err == nil ||
		err.Error() != "Parent directory does not exist: "+missingParent {
		t.Fatalf("err = %v", err)
	}
}

func TestValidateNewName(t *testing.T) {
	if err := ValidateNewName("正常名称.txt"); err != nil {
		t.Fatalf("valid name rejected: %v", err)
	}
	cases := []struct{ name, in, want string }{
		{"empty", "", "名称不能为空"},
		{"slash", "a/b", "名称不能包含字符「/」"},
		{"backslash", `a\b`, `名称不能包含字符「\」`},
		{"colon", "a:b", "名称不能包含字符「:」"},
		{"question", "a?b", "名称不能包含字符「?」"},
		{"fullwidth colon", "a：b", "名称不能包含字符「：」"},
		{"trailing dot", "abc.", "名称不能以点或空格结尾"},
		{"trailing space", "abc ", "名称不能以点或空格结尾"},
		{"con.txt", "con.txt", "「CON」是系统保留名称"},
		{"COM1", "COM1", "「COM1」是系统保留名称"},
		{"control char", "a\x01b", "名称不能包含字符「\x01」"},
	}
	for _, c := range cases {
		err := ValidateNewName(c.in)
		if err == nil {
			t.Errorf("%s: %q accepted", c.name, c.in)
			continue
		}
		if err.Error() != c.want {
			t.Errorf("%s: err = %q, want %q", c.name, err.Error(), c.want)
		}
	}
}

func TestRename(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "old.txt")
	mustWrite(t, src, 1)

	newPath, err := Rename(src, "new.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "new.txt")
	if !strings.EqualFold(newPath, want) {
		t.Errorf("new path = %q, want %q", newPath, want)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Errorf("old path still exists (err=%v)", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Errorf("new path missing: %v", err)
	}

	mustWrite(t, filepath.Join(dir, "taken.txt"), 1)
	other := filepath.Join(dir, "other.txt")
	mustWrite(t, other, 1)
	if _, err := Rename(other, "taken.txt"); err == nil || err.Error() != "「taken.txt」已存在" {
		t.Errorf("err = %v, want 「taken.txt」已存在", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("source removed on failure: %v", err)
	}

	missing := filepath.Join(dir, "missing.txt")
	if _, err := Rename(missing, "x.txt"); err == nil || err.Error() != "Path does not exist: "+missing {
		t.Errorf("err = %v, want Path does not exist: %s", err, missing)
	}

	if _, err := Rename(newPath, "sub/x.txt"); err == nil ||
		err.Error() != "名称不能包含字符「/」" {
		t.Errorf("err = %v, want separator rejection", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Errorf("source removed on validation failure: %v", err)
	}
}

func TestDisplayName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"notepad.exe", "notepad"},
		{"readme.MD", "readme"},
		{"photo.png", "photo.png"},
		{"noext", "noext"},
		{".gitignore", ".gitignore"},
	}
	for _, c := range cases {
		if got := DisplayName(c.in); got != c.want {
			t.Errorf("DisplayName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizePathKey(t *testing.T) {
	if a, b := NormalizePathKey("C:/a//b/"), NormalizePathKey(`c:\a\b`); a != b {
		t.Errorf("%q != %q", a, b)
	}
	if got, want := NormalizePathKey(`\\server\share\x`), `\server\share\x`; got != want {
		t.Errorf("UNC key = %q, want %q", got, want)
	}
	if got, want := NormalizePathKey("/home/User/Docs/"), "/home/User/Docs"; got != want {
		t.Errorf("POSIX key = %q, want %q (slashes normalized, case preserved)", got, want)
	}
	if got := NormalizePathKey("  /a/b  "); got != "/a/b" {
		t.Errorf("trimmed key = %q", got)
	}
}

func TestFormatSize(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0.0 B"},
		{1023, "1023.0 B"},
		{1024, "1.0 KB"},
		{1024 * 1024 * 3 / 2, "1.5 MB"},
		{3 * 1024 * 1024 * 1024, "3.0 GB"},
	}
	for _, c := range cases {
		if got := FormatSize(c.in); got != c.want {
			t.Errorf("FormatSize(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}
