package main

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The agent push must never use what SentinelOne flagged in 3.2.33: the
// administrative share, the remote service manager, shell or WMI process
// starts, credential delegation or encoded commands (AGENTS rule 123).
func TestAgentPushUsesOnlyPowerShellRemoting(t *testing.T) {
	raw, err := os.ReadFile(replAgentScriptName)
	if err != nil {
		t.Fatal(err)
	}
	code := regexp.MustCompile(`(?m)^\s*#.*$`).ReplaceAllString(string(raw), "")
	lower := strings.ToLower(code)
	for _, banned := range []string{"admin$", `c$`, "\\\\", "sc.exe", "new-service", "win32_process", "invoke-wmimethod", "invoke-cimmethod", "register-scheduledtask", "schtasks", "credssp", "-encodedcommand", "trustedhosts", "bypass", "cmd.exe", "cscript", "wscript", "add-type", "copy-item", "vssadmin", "wmic", "start-service", "set-service"} {
		if strings.Contains(lower, banned) {
			t.Errorf("Install-ReplicationAgent.ps1 uses %q", banned)
		}
	}
	for _, needed := range []string{"New-PSSession", "Invoke-Command", "Get-KerberosRemoting", "Get-AuthenticodeSignature", "SHA256", "--agent-install", "--agent-uninstall", "--receiver-service-install", "--receiver-service-answer", "Remove-PSSession"} {
		if !strings.Contains(code, needed) {
			t.Errorf("Install-ReplicationAgent.ps1 lacks %q", needed)
		}
	}
	for _, file := range []string{"repl_console_windows.go", "repl_agent_push.go", "repl_receiver_push_windows.go", "vmreceiver_install_windows.go"} {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"mgr.ConnectRemote", "ADMIN$", "NetShareGetInfo"} {
			if strings.Contains(string(source), banned) {
				t.Errorf("%s uses %q", file, banned)
			}
		}
	}
}

func TestAgentPushArgumentsHoldNoAccount(t *testing.T) {
	args := replAgentScriptArguments(`C:\r\Install-ReplicationAgent.ps1`, "Install", "app01.example.com", 44390, "Agent Folder", "SIMM-Agent.exe")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-ExecutionPolicy RemoteSigned") || strings.Contains(strings.ToLower(joined), "bypass") || strings.Contains(joined, "-Credential") || strings.Contains(joined, "password") {
		t.Fatalf("arguments: %v", args)
	}
	if !strings.Contains(joined, "-InputFromStdin") || !strings.Contains(joined, "-Port 44390") {
		t.Fatalf("arguments: %v", args)
	}
}

func TestAgentPushAnswerIsParsed(t *testing.T) {
	reply, err := replParseAgentAnswer(`{"ok":true,"key":"k123","thumbprint":"ABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABAB","computer":"APP01"}`)
	if err != nil || reply.Key != "k123" || reply.Computer != "APP01" {
		t.Fatalf("%+v %v", reply, err)
	}
	if _, err := replParseAgentAnswer(`{"ok":true,"key":"k123","thumbprint":""}`); err == nil {
		t.Fatal("a key without a thumbprint was accepted")
	}
	if _, err := replParseAgentAnswer(`{"ok":false,"error":"APP01 is not an administrator."}`); err == nil || err.Error() != "APP01 is not an administrator" {
		t.Fatalf("error: %v", err)
	}
	if _, err := replParseAgentAnswer(`{"ok":true,"removed":true}`); err != nil {
		t.Fatalf("uninstall answer: %v", err)
	}
	reply, err = replParseAgentAnswer(`{"ok":true,"thumbprint":"ABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABAB","code":"K7QMZ-2RT4X-9WBNP-H3VDA","computer":"NEWSRV","port":44380,"folder":"C:\\Received","addresses":["192.0.2.60"]}`)
	if err != nil || reply.Computer != "NEWSRV" || reply.Port != 44380 || reply.Folder != `C:\Received` || len(reply.Addresses) != 1 {
		t.Fatalf("receiver answer: %+v %v", reply, err)
	}
	if _, err := replParseAgentAnswer(`{"ok":true,"thumbprint":"ABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABAB","code":"SHORT"}`); err == nil {
		t.Fatal("a short pairing code was accepted")
	}
	if _, err := replParseAgentAnswer("not json"); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestUninstallReachesAServerAddedByAddressByItsName(t *testing.T) {
	cases := []struct{ address, name, want string }{
		{"172.16.2.20:44390", "DEPOTMAINNEW", "DEPOTMAINNEW"},
		{"172.16.2.20:44390", "", "172.16.2.20"},
		{"172.16.2.20:44390", "10.0.0.5", "172.16.2.20"},
		{"app01.example.com:44390", "APP01", "app01.example.com"},
		{"[2001:db8::5]:44390", "APP02", "APP02"},
		{"172.16.2.20", "bad name!", "172.16.2.20"},
	}
	for _, c := range cases {
		if got := replUninstallTarget(c.address, c.name); got != c.want {
			t.Errorf("replUninstallTarget(%q, %q) = %q, want %q", c.address, c.name, got, c.want)
		}
	}
}

func TestUninstallFailuresAreExplainedWithAFix(t *testing.T) {
	cases := map[string]string{
		"Type the DNS name of 172.16.2.20 instead of its address":                                            "retry",
		"opsuser is not an administrator on APP01. Removing the agent needs an administrator account there.": "account",
		"Connecting to remote server APP01 failed: Access is denied.":                                        "account",
		"WinRM cannot complete the operation":                                                                "retry",
		"The agent was not removed: service still running":                                                   "retry",
		"APP01 runs 32-bit Windows; the agent needs 64-bit Windows":                                          "forget",
		"something new": "retry",
	}
	for text, fix := range cases {
		advice := replUninstallExplain("APP01", text)
		if advice.Fix != fix || advice.Say == "" || advice.Do == "" {
			t.Errorf("%q: got %+v, want fix %q", text, advice, fix)
		}
	}
}

func TestPushedAgentRegistersByTheNameTheSessionReached(t *testing.T) {
	if got := replRegisterHost(replAgentScriptReply{Reach: "SERVER.contoso.local"}, "SERVER"); got != "SERVER.contoso.local" {
		t.Fatalf("got %q", got)
	}
	if got := replRegisterHost(replAgentScriptReply{}, "SERVER"); got != "SERVER" {
		t.Fatalf("got %q", got)
	}
	if got := replRegisterHost(replAgentScriptReply{Reach: "bad name"}, "SERVER"); got != "SERVER" {
		t.Fatalf("got %q", got)
	}
}

// A setup answer that does not arrive on the script's output is read from
// its protected answer file (rule 376).
func TestSetupAnswerIsReadFromItsFile(t *testing.T) {
	raw, err := os.ReadFile(replAgentScriptName)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "'@@AGENT@@' +"); n != 1 {
		t.Fatalf("%d places write the answer line; Write-Answer must be the only one", n)
	}
	same := func(b []byte) ([]byte, error) { return b, nil }
	path := filepath.Join(t.TempDir(), "answer.dat")
	if _, err := replReadAnswerFile(path, same); !os.IsNotExist(err) {
		t.Fatalf("a missing file: %v", err)
	}
	wide := []byte{}
	for _, c := range []byte(`{"ok":true,"computer":"APP01"}`) {
		wide = append(wide, c, 0)
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(wide)+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	text, err := replReadAnswerFile(path, same)
	if err != nil {
		t.Fatal(err)
	}
	if reply, err := replParseAgentAnswer(text); err != nil || reply.Computer != "APP01" {
		t.Fatalf("%+v %v", reply, err)
	}
	if _, err := replReadAnswerFile(path, func([]byte) ([]byte, error) { return nil, errors.New("another user") }); err == nil {
		t.Fatal("an answer protected for another user was read")
	}
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := replReadAnswerFile(path, same); err == nil {
		t.Fatal("a cut-off file was read")
	}
}

// A server that can't run VMs is refused before the setup sends it anything
// (rule 706): the check stands before the program is read and sent.
func TestReceiverSetupLooksForHyperVFirst(t *testing.T) {
	data, err := os.ReadFile("Install-ReplicationAgent.ps1")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	check, send := strings.Index(text, "throw ('NOHYPERV: "), strings.Index(text, "': sending the agent ('")
	if check < 0 || send < 0 || check > send {
		t.Fatalf("Hyper-V is looked for at %d, the program is sent at %d", check, send)
	}
	m := replNoHyperV("HV-ASH", errors.New("NOHYPERV: the Hyper-V role is not installed on HV-ASH."))
	if m == nil || !strings.Contains(m.Say, "is not a Hyper-V host") || !strings.Contains(m.Say, "Nothing was installed") {
		t.Fatalf("no role: %+v", m)
	}
	m = replNoHyperV("HV-ASH", errors.New("NOHYPERVTOOLS: the Hyper-V module is not installed on HV-ASH."))
	if m == nil || !strings.Contains(m.Say, "PowerShell tools") {
		t.Fatalf("no module: %+v", m)
	}
	if replNoHyperV("HV-ASH", nil) != nil || replNoHyperV("HV-ASH", errors.New("Access is denied.")) != nil {
		t.Fatal("another failure was taken for a missing Hyper-V role")
	}
}
