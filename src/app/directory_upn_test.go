package main

import (
	"strings"
	"testing"
)

func TestDirectoryUPNSuffixPreview(t *testing.T) {
	r := dxResult{AD: &dxAD{Domain: "corp.example.test", DomainDN: "DC=corp,DC=example,DC=test", Forest: "example.test"}}
	for _, tt := range []struct{ name, target, suffix, want string }{
		{"trim and fold", "DC=corp,DC=example,DC=test", " Login.Example.COM ", "login.example.com"},
		{"child object", "OU=People,DC=corp,DC=example,DC=test", "login.example.com", ""},
		{"other forest", "DC=elsewhere,DC=test", "login.example.com", ""},
		{"at sign", "DC=corp,DC=example,DC=test", "@example.com", ""},
		{"empty label", "DC=corp,DC=example,DC=test", "login..example.com", ""},
		{"invalid edge", "DC=corp,DC=example,DC=test", "-login.example.com", ""},
		{"long label", "DC=corp,DC=example,DC=test", strings.Repeat("a", 64) + ".com", ""},
		{"newline", "DC=corp,DC=example,DC=test", "login\n.example.com", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, req, err := dxManageOffer(r, "addupnsuffix:"+tt.target, []string{tt.suffix})
			if tt.want == "" {
				if err == nil {
					t.Fatal("invalid suffix or target accepted")
				}
				return
			}
			if err != nil || len(req.Items) != 1 || req.Items[0] != tt.want {
				t.Fatalf("got %#v, %v", req, err)
			}
		})
	}
}
