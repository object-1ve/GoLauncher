//go:build windows

package win

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
)

const (
	// autostartTaskName is the logon scheduled task that replaces the
	// HKCU\...\Run value: explorer runs Run entries one after another and waits
	// for each, which delays every entry behind them.
	autostartTaskName = "OopsLauncher"
	// legacyRunKey holds the value an older tauri-plugin-autostart wrote.
	legacyRunKey   = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	legacyRunValue = "OopsLauncher"

	createNoWindow = 0x08000000
)

// hiddenCommand keeps schtasks and reg from flashing a console window.
func hiddenCommand(program string, args ...string) *exec.Cmd {
	cmd := exec.Command(program, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return cmd
}

// outputMessage prefers stderr, the way the old app reported schtasks failures.
func outputMessage(out []byte) string {
	return strings.TrimSpace(string(out))
}

func xmlEscape(value string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
	).Replace(value)
}

// currentUser is the `DOMAIN\USERNAME` the task triggers on and runs as.
func currentUser() string {
	domain := os.Getenv("USERDOMAIN")
	user := os.Getenv("USERNAME")
	if domain == "" {
		return user
	}
	return domain + `\` + user
}

// taskXML builds the task definition schtasks /Create /XML registers.
func taskXML(exe string, args []string, user string) string {
	arguments := ""
	if len(args) > 0 {
		arguments = "\n      <Arguments>" + xmlEscape(strings.Join(args, " ")) + "</Arguments>"
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.4" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>OopsLauncher 登录自启动</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>%s</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>%s</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>false</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%s</Command>%s
    </Exec>
  </Actions>
</Task>
`, xmlEscape(user), xmlEscape(user), xmlEscape(exe), arguments)
}

// encodeTaskXML is UTF-16LE with a BOM: schtasks picks the encoding from the
// BOM and rejects the file as invalid XML without it.
func encodeTaskXML(xml string) []byte {
	units := utf16.Encode([]rune(xml))
	out := make([]byte, 0, 2+len(units)*2)
	out = append(out, 0xFF, 0xFE)
	for _, u := range units {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

// writeTaskXML writes the definition to a temp file and returns its path.
func writeTaskXML(xml string) (string, error) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("oopslauncher-autostart-%d.xml", os.Getpid()))
	if err := os.WriteFile(path, encodeTaskXML(xml), 0o600); err != nil {
		return "", fmt.Errorf("写入任务定义失败: %v", err)
	}
	return path, nil
}

// removeLegacyRunValue drops the old autostart entry so login does not start
// two copies; its absence is not a failure.
func removeLegacyRunValue() {
	_ = hiddenCommand("reg", "delete", legacyRunKey, "/v", legacyRunValue, "/f").Run()
}

// AutostartEnabled reports whether the logon scheduled task is registered.
func AutostartEnabled() bool {
	return hiddenCommand("schtasks", "/Query", "/TN", autostartTaskName).Run() == nil
}

// AutostartEnable registers (or overwrites) the logon task; args are the
// launch arguments, e.g. for starting minimized.
func AutostartEnable(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取程序路径失败: %v", err)
	}
	xmlPath, err := writeTaskXML(taskXML(exe, args, currentUser()))
	if err != nil {
		return err
	}
	out, runErr := hiddenCommand("schtasks", "/Create", "/TN", autostartTaskName, "/XML", xmlPath, "/F").CombinedOutput()
	_ = os.Remove(xmlPath)
	if runErr != nil {
		if _, ok := runErr.(*exec.ExitError); !ok {
			return fmt.Errorf("执行 schtasks 失败: %v", runErr)
		}
		return fmt.Errorf("注册登录计划任务失败: %s", outputMessage(out))
	}
	removeLegacyRunValue()
	return nil
}

// AutostartDisable deletes the logon task and the legacy Run value; a task
// that was never registered counts as success.
func AutostartDisable() error {
	out, runErr := hiddenCommand("schtasks", "/Delete", "/TN", autostartTaskName, "/F").CombinedOutput()
	if runErr != nil {
		if _, ok := runErr.(*exec.ExitError); !ok {
			return fmt.Errorf("执行 schtasks 失败: %v", runErr)
		}
		if AutostartEnabled() {
			return fmt.Errorf("删除登录计划任务失败: %s", outputMessage(out))
		}
	}
	removeLegacyRunValue()
	return nil
}
