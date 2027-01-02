//go:build windows

package win32

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"serverinventory/src/app/nativeui"
)

// readWindow is what a screen reader does, with the UI Automation client
// that comes with Windows: it finds the controls by name and uses them.
const readWindow = `$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
$A=[System.Windows.Automation.AutomationElement]
$w=$A::FromHandle([IntPtr]HWND)
$all=[System.Windows.Automation.Condition]::TrueCondition
$down=[System.Windows.Automation.TreeScope]::Descendants
function One($name,$type){
  foreach($e in $w.FindAll($down,$all)){ if($e.Current.Name -eq $name -and $e.Current.ControlType.ProgrammaticName -eq "ControlType.$type"){ return $e } }
  throw "no $type named $name"
}
$o=[ordered]@{}
$o.window=$w.Current.Name
$read=One 'Read' 'Button'
$stop=One 'Stop' 'Button'
$o.stopEnabled=$stop.Current.IsEnabled
$box=One 'Keep a copy' 'CheckBox'
$toggle=$box.GetCurrentPattern([System.Windows.Automation.TogglePattern]::Pattern)
$o.before="$($toggle.Current.ToggleState)"
$toggle.Toggle(); Start-Sleep -Milliseconds 500
$o.after="$($toggle.Current.ToggleState)"
$edit=One 'Server name' 'Edit'
$value=$edit.GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern)
$value.SetValue('APP09'); Start-Sleep -Milliseconds 500
$o.value=$value.Current.Value
$secret=One 'Password' 'Edit'
$o.isPassword=$secret.Current.IsPassword
$o.secret=$secret.GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern).Current.Value
$row=One 'APP02' 'ListItem'
$pick=$row.GetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern)
$pick.Select(); Start-Sleep -Milliseconds 500
$o.picked=$pick.Current.IsSelected
$list=$pick.Current.SelectionContainer.GetCurrentPattern([System.Windows.Automation.SelectionPattern]::Pattern).Current.GetSelection()
$o.selection=$list[0].Current.Name
$r=$read.Current.BoundingRectangle
$o.wide=[int]$r.Width
$p=New-Object System.Windows.Point(($r.X+$r.Width/2),($r.Y+$r.Height/2))
$o.under=$A::FromPoint($p).Current.Name
$up=[System.Windows.Automation.TreeWalker]::RawViewWalker.GetParent($read)
$o.parent=($up.Current.NativeWindowHandle -eq HWND)
$read.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke(); Start-Sleep -Milliseconds 500
$o|ConvertTo-Json -Compress`

func TestAScreenReaderUsesTheWindow(t *testing.T) {
	pressed := 0
	field := nativeui.NewTextField("", nil)
	secret := nativeui.NewTextField("Password", nil)
	secret.Password = true
	secret.SetValue("not to be read")
	stop := nativeui.SecondaryButton("Stop", "", func() { pressed += 100 })
	stop.Disabled = true
	tick := nativeui.NewCheckbox("Keep a copy", false, nil)
	list := nativeui.NewList([]*nativeui.ListColumn{{Key: "n", Title: "Server", Width: 200, Text: func(k string) string { return k }}},
		func() []string { return []string{"APP01", "APP02"} })
	list.FixedH = 120
	root := nativeui.VBox(8, nativeui.Text("Server name", 12, 400, nativeui.ToneText), field, secret,
		nativeui.HBox(8, nativeui.SecondaryButton("Read", "", func() { pressed++ }), stop), tick, list)
	var out []byte
	var runErr error
	err := Run(Options{Title: "Native reading test", Width: 500, Height: 420, Ready: func(w *Window) {
		w.Raise()
		go func() {
			defer w.Post(w.Close)
			script := strings.ReplaceAll(readWindow, "HWND", strconv.FormatUint(uint64(w.HWND()), 10))
			var enc []byte
			for _, u := range syscall.StringToUTF16(script)[:len(script)] {
				enc = append(enc, byte(u), byte(u>>8))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			out, runErr = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-EncodedCommand", base64.StdEncoding.EncodeToString(enc)).CombinedOutput()
		}()
	}}, nativeui.ThemeNamed("light"), root)
	if err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("%v: %s", runErr, out)
	}
	var got map[string]any
	at := strings.Index(string(out), "{")
	if at < 0 || json.NewDecoder(strings.NewReader(string(out[at:]))).Decode(&got) != nil {
		t.Fatalf("answer: %s", out)
	}
	t.Logf("read: %s", out)
	for k, want := range map[string]any{
		"window": "Native reading test", "stopEnabled": false, "before": "Off", "after": "On", "value": "APP09",
		"isPassword": true, "secret": "", "picked": true, "selection": "APP02", "parent": true,
	} {
		if got[k] != want {
			t.Errorf("%s: read %v, want %v", k, got[k], want)
		}
	}
	// Another window can lie over this one on a shared desktop; what is
	// found at the point is then not ours, but never another control of ours.
	if u, _ := got["under"].(string); u == "Stop" || u == "Keep a copy" || u == "Server name" {
		t.Errorf("under the Read button: %s", u)
	}
	if wide, _ := got["wide"].(float64); wide < 20 {
		t.Errorf("the Read button is %v wide", wide)
	}
	if !tick.Checked || field.Value != "APP09" || list.Selected != "APP02" || pressed != 1 {
		t.Errorf("ticked %v, field %q, row %q, pressed %d", tick.Checked, field.Value, list.Selected, pressed)
	}
}
