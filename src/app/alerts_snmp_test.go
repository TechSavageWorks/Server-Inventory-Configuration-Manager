package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

// berNode is a decoded BER element for the tests.
type berNode struct {
	tag  byte
	val  []byte
	kids []berNode
	at   int // offset of the value in the outer buffer
}

func berDecode(t *testing.T, b []byte, base int) []berNode {
	t.Helper()
	out := []berNode{}
	for i := 0; i < len(b); {
		tag := b[i]
		i++
		n := int(b[i])
		i++
		if n&0x80 != 0 {
			k := n & 0x7f
			n = 0
			for j := 0; j < k; j++ {
				n = n<<8 | int(b[i])
				i++
			}
		}
		if i+n > len(b) {
			t.Fatalf("BER length runs past the end at %d", base+i)
		}
		node := berNode{tag: tag, val: b[i : i+n], at: base + i}
		if tag == 0x30 || tag&0xa0 == 0xa0 {
			node.kids = berDecode(t, node.val, base+i)
		}
		out = append(out, node)
		i += n
	}
	return out
}

func berIntVal(b []byte) int64 {
	var v int64
	if len(b) > 0 && b[0]&0x80 != 0 {
		v = -1
	}
	for _, c := range b {
		v = v<<8 | int64(c)
	}
	return v
}

func berOIDText(b []byte) string {
	parts := []string{}
	var v uint64
	first := true
	for _, c := range b {
		v = v<<7 | uint64(c&0x7f)
		if c&0x80 == 0 {
			if first {
				a := v / 40
				if a > 2 {
					a = 2
				}
				parts = append(parts, fmtInt(int(a)), fmtInt(int(v-a*40)))
				first = false
			} else {
				parts = append(parts, fmtInt(int(v)))
			}
			v = 0
		}
	}
	return strings.Join(parts, ".")
}

func fmtInt(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

// trapVarbinds returns the varbinds of a trap PDU as OID to value.
func trapVarbinds(t *testing.T, pdu berNode) (map[string]string, string) {
	t.Helper()
	if pdu.tag != 0xa7 || len(pdu.kids) != 4 {
		t.Fatalf("not a trap PDU: %x", pdu.tag)
	}
	vals := map[string]string{}
	trapOID := ""
	for _, vb := range pdu.kids[3].kids {
		oid := berOIDText(vb.kids[0].val)
		v := vb.kids[1]
		switch v.tag {
		case 0x06:
			vals[oid] = berOIDText(v.val)
		default:
			vals[oid] = string(v.val)
		}
		if oid == snmpOIDTrapOID {
			trapOID = vals[oid]
		}
	}
	return vals, trapOID
}

func snmpTestEvent() alEvent {
	return alEvent{ID: "ev1", Kind: alCutoverFailed, Title: "Cutover failed", Severity: "error", Name: "APP01", Detail: "The final round failed.", PlanName: "Wave 1", Time: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
}

func TestSNMPKeyLocalizationMatchesRFC3414(t *testing.T) {
	engine, _ := hex.DecodeString("000000000000000000000002")
	got := hex.EncodeToString(snmpLocalizeKey(snmpAuthSHA, "maplesyrup", engine))
	if got != "6695febc9288e36282235fc7151f128497b38f3f" {
		t.Fatalf("SHA key %s", got)
	}
	if len(snmpLocalizeKey(snmpAuthSHA256, "maplesyrup", engine)) != 32 {
		t.Fatal("SHA-256 key length")
	}
}

func TestSNMPBERIntegersAndOIDs(t *testing.T) {
	for v, want := range map[int64]string{0: "020100", 127: "02017f", 128: "02020080", 256: "02020100", -1: "0201ff", 65507: "020300ffe3"} {
		if got := hex.EncodeToString(snmpInt(v)); got != want {
			t.Fatalf("%d: %s, want %s", v, got, want)
		}
	}
	o, err := snmpOIDEnc("1.3.6.1.4.1.32473.1.0.4")
	if err != nil || berOIDText(o[2:]) != "1.3.6.1.4.1.32473.1.0.4" {
		t.Fatalf("OID %x %v", o, err)
	}
	if _, err := snmpOIDEnc("1.x"); err == nil {
		t.Fatal("a bad OID was encoded")
	}
}

func TestSNMPv2cTrapCarriesTheEvent(t *testing.T) {
	c := alChannel{Kind: alKindSNMP, Host: "192.0.2.10", SNMPVersion: snmpV2c}
	if err := validateSNMPChannel(&c); err != nil {
		t.Fatal(err)
	}
	msgs, err := snmpMessages(c, alSecrets{Community: "monitor"}, []alEvent{snmpTestEvent()}, "ADMIN01", time.Now())
	if err != nil || len(msgs) != 1 {
		t.Fatal(err)
	}
	top := berDecode(t, msgs[0], 0)
	if len(top) != 1 || len(top[0].kids) != 3 || berIntVal(top[0].kids[0].val) != 1 || string(top[0].kids[1].val) != "monitor" {
		t.Fatal("not an SNMPv2c message")
	}
	vals, trap := trapVarbinds(t, top[0].kids[2])
	if trap != snmpDefaultEnterprise+".0.4" {
		t.Fatalf("trap OID %s", trap)
	}
	if vals[snmpDefaultEnterprise+".1.4.0"] != "APP01" || vals[snmpDefaultEnterprise+".1.6.0"] != "Wave 1" || vals[snmpDefaultEnterprise+".1.9.0"] != "ADMIN01" || vals[snmpDefaultEnterprise+".1.8.0"] != "2026-12-09T10:00:00Z" {
		t.Fatalf("varbinds %v", vals)
	}
}

func TestSNMPv3TrapIsSignedAndEncrypted(t *testing.T) {
	for _, auth := range []string{snmpAuthSHA, snmpAuthSHA256} {
		c := alChannel{Kind: alKindSNMP, Host: "nms.example.com", SNMPVersion: snmpV3, User: "simm", SNMPAuth: auth, SNMPPriv: snmpPrivAES}
		if err := validateSNMPChannel(&c); err != nil {
			t.Fatal(err)
		}
		sec := alSecrets{AuthKey: "auth-pass-1", PrivKey: "priv-pass-2"}
		now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
		msgs, err := snmpMessages(c, sec, []alEvent{snmpTestEvent()}, "ADMIN01", now)
		if err != nil {
			t.Fatal(err)
		}
		msg := msgs[0]
		top := berDecode(t, msg, 0)[0]
		if berIntVal(top.kids[0].val) != 3 {
			t.Fatal("version")
		}
		flags := top.kids[1].kids[2].val
		if len(flags) != 1 || flags[0] != 0x03 {
			t.Fatalf("flags %x", flags)
		}
		usm := berDecode(t, top.kids[2].val, top.kids[2].at)[0]
		engine, _ := hex.DecodeString(c.EngineID)
		if !bytes.Equal(usm.kids[0].val, engine) || string(usm.kids[3].val) != "simm" {
			t.Fatal("engine or user")
		}
		boots, etime := berIntVal(usm.kids[1].val), berIntVal(usm.kids[2].val)
		authParam := usm.kids[4]
		if len(authParam.val) != snmpAuthParamLen(auth) {
			t.Fatalf("MAC length %d", len(authParam.val))
		}
		// The MAC is over the message with the MAC zeroed.
		check := append([]byte{}, msg...)
		copy(check[authParam.at:], make([]byte, len(authParam.val)))
		mac := hmac.New(snmpHash(auth), snmpLocalizeKey(auth, sec.AuthKey, engine))
		mac.Write(check)
		if !hmac.Equal(mac.Sum(nil)[:len(authParam.val)], authParam.val) {
			t.Fatalf("%s: the MAC does not match", auth)
		}
		// The scoped PDU decrypts with the privacy key and the salt.
		privKey := snmpLocalizeKey(auth, sec.PrivKey, engine)[:16]
		plain, err := snmpAESCrypt(privKey, boots, etime, usm.kids[5].val, top.kids[3].val, false)
		if err != nil {
			t.Fatal(err)
		}
		scoped := berDecode(t, plain, 0)[0]
		if !bytes.Equal(scoped.kids[0].val, engine) {
			t.Fatal("context engine")
		}
		_, trap := trapVarbinds(t, scoped.kids[2])
		if trap != snmpDefaultEnterprise+".0.4" {
			t.Fatalf("trap OID %s", trap)
		}
		if bytes.Contains(msg, []byte("APP01")) {
			t.Fatal("the encrypted trap shows the VM's name")
		}
	}
}

func TestSNMPChannelValidationAndSecrets(t *testing.T) {
	for _, c := range []alChannel{
		{Kind: alKindSNMP, Host: "bad host"},
		{Kind: alKindSNMP, Host: "nms", Port: 70000},
		{Kind: alKindSNMP, Host: "nms", Enterprise: "1.2.3"},
		{Kind: alKindSNMP, Host: "nms", SNMPVersion: "v1"},
		{Kind: alKindSNMP, Host: "nms", SNMPVersion: snmpV3},
		{Kind: alKindSNMP, Host: "nms", SNMPVersion: snmpV3, User: "u", SNMPAuth: "md5"},
		{Kind: alKindSNMP, Host: "nms", SNMPVersion: snmpV3, User: "u", SNMPPriv: "des"},
	} {
		c := c
		if validateSNMPChannel(&c) == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
	m, _ := alTestManager(t, &alFakeSender{})
	in := alSettingsInput{Enabled: true, Channels: []alChannelInput{{alChannel: alChannel{ID: "nms", Name: "NMS", Kind: alKindSNMP, Enabled: true, Host: "192.0.2.20", SNMPVersion: snmpV3, User: "simm"}, Secrets: map[string]string{"authKey": "auth-secret-1", "privKey": "priv-secret-2", "community": "public-x"}}}}
	if err := m.Save(in); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(m.settingsPath())
	view := m.View()
	blob, _ := json.Marshal(view)
	for _, s := range []string{"auth-secret-1", "priv-secret-2", "public-x"} {
		if strings.Contains(string(raw), s) || strings.Contains(string(blob), s) {
			t.Fatalf("%s reached the file or the view", s)
		}
	}
	ch := view.Settings.Channels[0]
	if ch.Port != 162 || ch.SNMPAuth != snmpAuthSHA256 || ch.SNMPPriv != snmpPrivAES || ch.Enterprise != snmpDefaultEnterprise || !ch.Has["authKey"] || !ch.Has["privKey"] || ch.Has["community"] || ch.Problem != "" || ch.EngineID == "" {
		t.Fatalf("view %+v", ch)
	}
	// The engine ID stays when the page saves without it.
	engine := ch.EngineID
	in.Channels[0].Secrets, in.Channels[0].EngineID = nil, ""
	if err := m.Save(in); err != nil {
		t.Fatal(err)
	}
	if m.View().Settings.Channels[0].EngineID != engine {
		t.Fatal("saving changed the engine ID")
	}
	// v2c without a community cannot send.
	in.Channels[0].SNMPVersion = snmpV2c
	if err := m.Save(in); err != nil {
		t.Fatal(err)
	}
	if p := m.View().Settings.Channels[0].Problem; !strings.Contains(p, "community") {
		t.Fatalf("problem %q", p)
	}
}

func TestSNMPSenderSendsOneDatagramPerEvent(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer pc.Close()
	port := pc.LocalAddr().(*net.UDPAddr).Port
	s := newAlNetSender("ADMIN01")
	c := alChannel{Kind: alKindSNMP, Host: "127.0.0.1", Port: port, SNMPVersion: snmpV2c}
	if err := validateSNMPChannel(&c); err != nil {
		t.Fatal(err)
	}
	if err := s.sendSNMP(context.Background(), c, alSecrets{Community: "c"}, []alEvent{snmpTestEvent(), snmpTestEvent()}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 65536)
	for i := 0; i < 2; i++ {
		_ = pc.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, _, err := pc.ReadFrom(buf)
		if err != nil || n < 50 {
			t.Fatalf("datagram %d: %v", i, err)
		}
	}
}

func TestSNMPMIBNamesEveryEvent(t *testing.T) {
	for kind, n := range snmpEventNumbers {
		if !strings.Contains(snmpMIBText, "{ simmNotifications "+fmtInt(n)+" }") {
			t.Fatalf("the MIB lacks %s (%d)", kind, n)
		}
	}
	for _, e := range alEventCatalog {
		if _, ok := snmpEventNumbers[e.ID]; !ok {
			t.Fatalf("event %s has no trap number", e.ID)
		}
	}
	docs, err := os.ReadFile("../../docs/snmp/SERVER-INVENTORY-MIGRATION-MIB.txt")
	if err != nil || string(docs) != snmpMIBText {
		t.Fatal("docs/snmp holds a different MIB")
	}
}
