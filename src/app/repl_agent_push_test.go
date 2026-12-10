package main

import (
	"os"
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
	for _, needed := range []string{"New-PSSession", "Invoke-Command", "Get-KerberosRemoting", "Get-AuthenticodeSignature", "SHA256", "--agent-install", "--agent-uninstall", "--receiver-service-install", "Remove-PSSession"} {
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
