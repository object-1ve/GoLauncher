//go:build windows

package win

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestSharedIconKeyDirectory(t *testing.T) {
	dir := t.TempDir()
	if got := SharedIconKey(dir, 64); got != "dir:64" {
		t.Errorf("SharedIconKey(%q, 64) = %q, want %q", dir, got, "dir:64")
	}
}

func TestSharedIconKeyPerFileExtension(t *testing.T) {
	// A .exe name that does not exist still keys on its full path.
	path := filepath.Join(t.TempDir(), "Game.EXE")
	got := SharedIconKey(path, 48)
	want := "file:48:" + strings.ToLower(path)
	if got != want {
		t.Errorf("SharedIconKey(%q, 48) = %q, want %q", path, got, want)
	}
}

func TestSharedIconKeyExtensionIsLowerCased(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Notes.TXT")
	if got := SharedIconKey(path, 32); got != "ext:32:txt" {
		t.Errorf("SharedIconKey(%q, 32) = %q, want %q", path, got, "ext:32:txt")
	}
}

func TestSharedIconKeyNoExtension(t *testing.T) {
	path := filepath.Join(t.TempDir(), "README")
	if got := SharedIconKey(path, 32); got != "ext:32:" {
		t.Errorf("SharedIconKey(%q, 32) = %q, want %q", path, got, "ext:32:")
	}
}

func TestSharedIconKeyUsesGivenSize(t *testing.T) {
	dir := t.TempDir()
	if a, b := SharedIconKey(dir, 64), SharedIconKey(dir, 128); a == b {
		t.Errorf("SharedIconKey ignores size: %q for both 64 and 128", a)
	}
	if got := SharedIconKey(dir, 64); got != "dir:64" {
		t.Errorf("SharedIconKey(dir, 64) = %q, want %q", got, "dir:64")
	}
	if got := SharedIconKey(dir, 128); got != "dir:128" {
		t.Errorf("SharedIconKey(dir, 128) = %q, want %q", got, "dir:128")
	}
}

func TestSharedKeyIsGeneric(t *testing.T) {
	for _, key := range []string{"dir:64", "ext:64:txt"} {
		if !SharedKeyIsGeneric(key) {
			t.Errorf("SharedKeyIsGeneric(%q) = false, want true", key)
		}
	}
	if SharedKeyIsGeneric("file:64:c:\\apps\\game.exe") {
		t.Error(`SharedKeyIsGeneric("file:64:...") = true, want false`)
	}
}

func TestTaskXMLEscaping(t *testing.T) {
	xml := taskXML(`C:\a&b<c>d"e\app.exe`, []string{`--flag="x&y"`}, `DOMAIN\user`)
	for _, want := range []string{
		"<Command>C:\\a&amp;b&lt;c&gt;d&quot;e\\app.exe</Command>",
		`<Arguments>--flag=&quot;x&amp;y&quot;</Arguments>`,
		"<UserId>DOMAIN\\user</UserId>",
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("taskXML missing %q\n%s", want, xml)
		}
	}
}

func TestTaskXMLNoArgumentsElementWhenEmpty(t *testing.T) {
	xml := taskXML(`C:\app.exe`, nil, "user")
	if strings.Contains(xml, "<Arguments>") {
		t.Errorf("taskXML emitted <Arguments> for empty args\n%s", xml)
	}
	if !strings.Contains(xml, "<Command>C:\\app.exe</Command>") {
		t.Errorf("taskXML missing the command element\n%s", xml)
	}
}

func TestTaskXMLLogonSettings(t *testing.T) {
	xml := taskXML(`C:\app.exe`, []string{"--minimized"}, "user")
	for _, want := range []string{
		`<Task version="1.4"`,
		"<LogonTrigger>",
		"<LogonType>InteractiveToken</LogonType>",
		"<RunLevel>LeastPrivilege</RunLevel>",
		"<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>",
		"<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>",
		"<Priority>7</Priority>",
		"<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>",
		"<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>",
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("taskXML missing %q\n%s", want, xml)
		}
	}
}

func TestEncodeTaskXMLIsUTF16LEWithBOM(t *testing.T) {
	xml := taskXML(`C:\app.exe`, nil, "user")
	got := encodeTaskXML(xml)
	if len(got) < 2 || got[0] != 0xFF || got[1] != 0xFE {
		t.Fatalf("encodeTaskXML = % x, want a FF FE BOM", got[:min(2, len(got))])
	}
	if len(got) != 2+2*len([]rune(xml)) {
		t.Errorf("encodeTaskXML wrote %d bytes, want %d", len(got), 2+2*len([]rune(xml)))
	}
	// Decoding the units back must reproduce the source exactly.
	units := make([]uint16, 0, (len(got)-2)/2)
	for i := 2; i+1 < len(got); i += 2 {
		units = append(units, uint16(got[i])|uint16(got[i+1])<<8)
	}
	if decoded := string(utf16.Decode(units)); decoded != xml {
		t.Errorf("encodeTaskXML round trip mismatch:\n%q\n%q", decoded, xml)
	}
}

func TestDriveFormatting(t *testing.T) {
	if got := driveDisplayName('C'); got != "本地磁盘 (C:)" {
		t.Errorf("driveDisplayName('C') = %q, want %q", got, "本地磁盘 (C:)")
	}
	if got := driveRoot('C'); got != `C:\` {
		t.Errorf("driveRoot('C') = %q, want %q", got, `C:\`)
	}
	if got := driveDisplayName('D'); got != "本地磁盘 (D:)" {
		t.Errorf("driveDisplayName('D') = %q, want %q", got, "本地磁盘 (D:)")
	}
	if got := driveRoot('D'); got != `D:\` {
		t.Errorf("driveRoot('D') = %q, want %q", got, `D:\`)
	}
}

func TestClampIconSize(t *testing.T) {
	for _, tc := range []struct{ in, want int }{
		{0, 16}, {-5, 16}, {15, 16}, {16, 16},
		{48, 48}, {256, 256}, {257, 256}, {4096, 256},
	} {
		if got := clampIconSize(tc.in); got != tc.want {
			t.Errorf("clampIconSize(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestResolveShortcutRejectsNonShortcuts(t *testing.T) {
	// No .lnk exists and none is needed: a non-shortcut path must come back
	// unchanged with ok=false.
	for _, path := range []string{
		filepath.Join(t.TempDir(), "app.exe"),
		filepath.Join(t.TempDir(), "notes.txt"),
		"",
	} {
		target, args, ok := ResolveShortcut(path)
		if ok {
			t.Errorf("ResolveShortcut(%q) ok = true, want false", path)
		}
		if target != path {
			t.Errorf("ResolveShortcut(%q) target = %q, want the input back", path, target)
		}
		if args != "" {
			t.Errorf("ResolveShortcut(%q) args = %q, want empty", path, args)
		}
	}
}

func TestResolveShortcutRejectsMissingLnk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.LNK")
	target, args, ok := ResolveShortcut(path)
	if ok || target != path || args != "" {
		t.Errorf("ResolveShortcut(%q) = (%q, %q, %v), want (%q, \"\", false)", path, target, args, ok, path)
	}
}

func TestIsUninstallPath(t *testing.T) {
	for _, path := range []string{
		`C:\ProgramData\Microsoft\Windows\Start Menu\Programs\Uninstall Foo.lnk`,
		`C:\ProgramData\Microsoft\Windows\Start Menu\Programs\UNINSTALL.lnk`,
		`C:\ProgramData\Microsoft\Windows\Start Menu\Programs\卸载 某某.lnk`,
	} {
		if !isUninstallPath(path) {
			t.Errorf("isUninstallPath(%q) = false, want true", path)
		}
	}
	for _, path := range []string{
		`C:\ProgramData\Microsoft\Windows\Start Menu\Programs\Tools\Foo.lnk`,
		`C:\ProgramData\Microsoft\Windows\Start Menu\Programs\安装 某某.lnk`,
	} {
		if isUninstallPath(path) {
			t.Errorf("isUninstallPath(%q) = true, want false", path)
		}
	}
}

func TestIsReparsePointOnPlainTempDir(t *testing.T) {
	dir := t.TempDir()
	if IsReparsePoint(dir) {
		t.Errorf("IsReparsePoint(%q) = true for a plain directory", dir)
	}
	file := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if IsReparsePoint(file) {
		t.Errorf("IsReparsePoint(%q) = true for a plain file", file)
	}
	if IsReparsePoint(filepath.Join(dir, "missing")) {
		t.Error("IsReparsePoint of a missing path = true, want false")
	}
}

func TestIconCacheEvictsOldestAtLimit(t *testing.T) {
	c := iconCache{entries: make(map[string]string)}
	for i := range iconCacheLimit {
		c.put(string(rune('a'+i%26))+strings.Repeat("x", i), "icon")
	}
	if len(c.entries) != iconCacheLimit {
		t.Fatalf("cache holds %d entries, want %d", len(c.entries), iconCacheLimit)
	}
	c.put("fresh", "icon")
	if len(c.entries) != iconCacheLimit-iconCacheLimit/4 {
		t.Errorf("after eviction cache holds %d entries, want %d", len(c.entries), iconCacheLimit-iconCacheLimit/4)
	}
	if _, ok := c.get("fresh"); !ok {
		t.Error("the newest key was evicted")
	}
	if _, ok := c.get("a" + strings.Repeat("x", 0)); ok {
		t.Error("the oldest key survived eviction")
	}
}

func TestEncodeIconPrefix(t *testing.T) {
	got := encodeIcon([]byte{0x89, 'P', 'N', 'G'})
	if !strings.HasPrefix(got, "data:image/png;base64,") {
		t.Errorf("encodeIcon = %q, want a data:image/png;base64 prefix", got)
	}
	if got != "data:image/png;base64,iVBORw==" {
		t.Errorf("encodeIcon = %q, want %q", got, "data:image/png;base64,iVBORw==")
	}
}
