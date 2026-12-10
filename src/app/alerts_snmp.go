package main

// SNMP traps for alerts (rule 227). An SNMP channel sends each alert as one
// SNMPv2c or SNMPv3 trap over UDP to a monitoring system (PRTG, LibreNMS,
// SolarWinds, Zabbix, snmptrapd). Everything here is written by hand from
// RFC 3416 (the PDU), RFC 3412 and 3414 (SNMPv3 messages and the user-based
// security model, HMAC-SHA-96), RFC 7860 (HMAC-SHA-256-192) and RFC 3826
// (AES-128 in CFB mode), with no library. The application is its own SNMP
// engine: its engine ID is made once per channel and shown, so the receiver
// can be told the user, the engine ID and both passwords. Traps carry the
// event's kind, severity, title, name, detail, plan and time as strings
// under the channel's enterprise OID; the MIB that names them is
// docs/snmp/SERVER-INVENTORY-MIGRATION-MIB.txt, also saved from the page.

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed SERVER-INVENTORY-MIGRATION-MIB.txt
var snmpMIBText string

const (
	alKindSNMP = "snmp"

	snmpV2c = "v2c"
	snmpV3  = "v3"

	snmpAuthSHA    = "sha"
	snmpAuthSHA256 = "sha256"
	snmpPrivAES    = "aes"
	snmpPrivNone   = "none"

	// snmpDefaultEnterprise is the IANA documentation enterprise number
	// (RFC 5612). Organizations with their own number can use it instead.
	snmpDefaultEnterprise = "1.3.6.1.4.1.32473.1"
	snmpDefaultPort       = 162
	snmpMaxValue          = 1024
)

var (
	snmpOIDPattern    = regexp.MustCompile(`^1\.3\.6\.1\.4\.1(\.[0-9]{1,9}){1,20}$`)
	snmpUserPattern   = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,32}$`)
	snmpEnginePattern = regexp.MustCompile(`^[0-9a-f]{10,64}$`)

	snmpOIDSysUpTime   = "1.3.6.1.2.1.1.3.0"
	snmpOIDTrapOID     = "1.3.6.1.6.3.1.1.4.1.0"
	snmpStarted        = time.Now()
	snmpEngineTimeBase = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
)

// snmpEventNumbers give each event its notification number under
// <enterprise>.0. They never change once published.
var snmpEventNumbers = map[string]int{
	alJobFailed:      1,
	alRPO:            2,
	alCutoverDone:    3,
	alCutoverFailed:  4,
	alTestReady:      5,
	alVerifyFailed:   6,
	alAgentOffline:   7,
	alCleared:        8,
	alRolledBack:     9,
	alCutoverBlocked: 10,
	alSourceDown:     11,
	alFailedOver:     12,
	alSourceBack:     13,
	alReplicaCheck:   14,
	alTestSend:       99,
}

// snmpObjects are the varbinds under <enterprise>.1, in this order.
var snmpObjects = []struct {
	n   int
	get func(e alEvent, computer string) string
}{
	{1, func(e alEvent, _ string) string { return e.Kind }},
	{2, func(e alEvent, _ string) string { return e.Severity }},
	{3, func(e alEvent, _ string) string { return e.Title }},
	{4, func(e alEvent, _ string) string { return e.Name }},
	{5, func(e alEvent, _ string) string {
		d := e.Detail
		if e.Reason != "" {
			d = strings.TrimSpace(d + " " + e.Reason)
		}
		return d
	}},
	{6, func(e alEvent, _ string) string { return e.PlanName }},
	{7, func(e alEvent, _ string) string { return e.State }},
	{8, func(e alEvent, _ string) string { return e.Time.UTC().Format(time.RFC3339) }},
	{9, func(_ alEvent, c string) string { return c }},
	{10, func(e alEvent, _ string) string { return e.ID }},
}

// validateSNMPChannel checks an SNMP channel's own fields (the shared ones
// are checked by validateAlChannel).
func validateSNMPChannel(c *alChannel) error {
	c.Host = strings.TrimSpace(c.Host)
	if net.ParseIP(c.Host) == nil && !alHostPattern.MatchString(c.Host) {
		return errors.New("type the monitoring system's name or address, for example nms.example.com.")
	}
	if c.Port == 0 {
		c.Port = snmpDefaultPort
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("the port is 1 to 65535.")
	}
	c.Enterprise = strings.TrimSpace(c.Enterprise)
	if c.Enterprise == "" {
		c.Enterprise = snmpDefaultEnterprise
	}
	if !snmpOIDPattern.MatchString(c.Enterprise) {
		return errors.New("the enterprise OID starts 1.3.6.1.4.1, for example 1.3.6.1.4.1.32473.1.")
	}
	switch c.SNMPVersion {
	case "":
		c.SNMPVersion = snmpV2c
	case snmpV2c, snmpV3:
	default:
		return errors.New("choose SNMPv2c or SNMPv3.")
	}
	if c.SNMPVersion == snmpV2c {
		c.User, c.SNMPAuth, c.SNMPPriv = "", "", ""
	} else {
		c.User = strings.TrimSpace(c.User)
		if !snmpUserPattern.MatchString(c.User) {
			return errors.New("type the SNMPv3 user name: letters, digits, dots, dashes, at most 32.")
		}
		if c.SNMPAuth == "" {
			c.SNMPAuth = snmpAuthSHA256
		}
		if c.SNMPAuth != snmpAuthSHA && c.SNMPAuth != snmpAuthSHA256 {
			return errors.New("choose SHA or SHA-256 to sign the traps.")
		}
		if c.SNMPPriv == "" {
			c.SNMPPriv = snmpPrivAES
		}
		if c.SNMPPriv != snmpPrivAES && c.SNMPPriv != snmpPrivNone {
			return errors.New("choose AES-128 or no encryption.")
		}
	}
	c.EngineID = strings.ToLower(strings.TrimSpace(c.EngineID))
	if c.EngineID == "" {
		c.EngineID = snmpNewEngineID()
	}
	if !snmpEnginePattern.MatchString(c.EngineID) || len(c.EngineID)%2 != 0 {
		return errors.New("the engine ID is 5 to 32 bytes in hex.")
	}
	c.Security, c.From, c.To, c.Auth, c.Tenant, c.ClientID, c.URLHint, c.HeaderName = "", "", nil, "", "", "", "", ""
	return nil
}

// snmpNewEngineID makes an RFC 3411 engine ID in the octets format:
// enterprise 32473 with the top bit set, format 5 and eight random bytes.
func snmpNewEngineID() string {
	b := make([]byte, 13)
	binary.BigEndian.PutUint32(b, 0x80000000|32473)
	b[4] = 5
	_, _ = rand.Read(b[5:])
	return hex.EncodeToString(b)
}

// snmpChannelProblem says why an SNMP channel cannot send.
func snmpChannelProblem(c alChannel, sec alSecrets) string {
	if c.SNMPVersion == snmpV3 {
		if len(sec.AuthKey) < 8 {
			return "Type the SNMPv3 authentication password (at least 8 characters)."
		}
		if c.SNMPPriv == snmpPrivAES && len(sec.PrivKey) < 8 {
			return "Type the SNMPv3 encryption password (at least 8 characters)."
		}
		return ""
	}
	if sec.Community == "" {
		return "Type the community string the monitoring system expects."
	}
	return ""
}

// --- BER encoding -----------------------------------------------------------

func snmpBerLen(n int) []byte {
	if n < 0x80 {
		return []byte{byte(n)}
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte(n)}, b...)
		n >>= 8
	}
	return append([]byte{0x80 | byte(len(b))}, b...)
}

func snmpTLV(tag byte, value []byte) []byte {
	out := append([]byte{tag}, snmpBerLen(len(value))...)
	return append(out, value...)
}

func snmpSeq(parts ...[]byte) []byte { return snmpTLV(0x30, bytes.Join(parts, nil)) }

func snmpInt(v int64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(v))
	// Strip redundant leading bytes.
	for len(b) > 1 && ((b[0] == 0 && b[1]&0x80 == 0) || (b[0] == 0xff && b[1]&0x80 != 0)) {
		b = b[1:]
	}
	return snmpTLV(0x02, b)
}

// berUint encodes an unsigned value with an application tag (TimeTicks 0x43).
func snmpUint(tag byte, v uint32) []byte {
	b := []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
	for len(b) > 1 && b[0] == 0 {
		b = b[1:]
	}
	if b[0]&0x80 != 0 {
		b = append([]byte{0}, b...)
	}
	return snmpTLV(tag, b)
}

func snmpOctets(b []byte) []byte { return snmpTLV(0x04, b) }

func snmpOIDEnc(oid string) ([]byte, error) {
	parts := strings.Split(oid, ".")
	if len(parts) < 2 {
		return nil, errors.New("an OID needs two parts")
	}
	n := make([]uint64, len(parts))
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%q is not an OID", oid)
		}
		n[i] = v
	}
	if n[0] > 2 || (n[0] < 2 && n[1] > 39) {
		return nil, fmt.Errorf("%q is not an OID", oid)
	}
	out := []byte{}
	out = append(out, snmpBase128(n[0]*40+n[1])...)
	for _, v := range n[2:] {
		out = append(out, snmpBase128(v)...)
	}
	return snmpTLV(0x06, out), nil
}

func snmpBase128(v uint64) []byte {
	b := []byte{byte(v & 0x7f)}
	for v >>= 7; v > 0; v >>= 7 {
		b = append([]byte{0x80 | byte(v&0x7f)}, b...)
	}
	return b
}

// --- trap PDU ---------------------------------------------------------------

// snmpTrapPDU builds an SNMPv2-Trap-PDU for one event.
func snmpTrapPDU(c alChannel, e alEvent, computer string, requestID int32) ([]byte, error) {
	num, ok := snmpEventNumbers[e.Kind]
	if !ok {
		num = 98
	}
	enterprise := c.Enterprise
	if enterprise == "" {
		enterprise = snmpDefaultEnterprise
	}
	vbs := [][]byte{}
	add := func(oid string, value []byte) error {
		o, err := snmpOIDEnc(oid)
		if err != nil {
			return err
		}
		vbs = append(vbs, snmpSeq(o, value))
		return nil
	}
	ticks := uint32(time.Since(snmpStarted) / (10 * time.Millisecond))
	if err := add(snmpOIDSysUpTime, snmpUint(0x43, ticks)); err != nil {
		return nil, err
	}
	trapOID, err := snmpOIDEnc(enterprise + ".0." + strconv.Itoa(num))
	if err != nil {
		return nil, err
	}
	if err := add(snmpOIDTrapOID, trapOID); err != nil {
		return nil, err
	}
	for _, o := range snmpObjects {
		v := o.get(e, computer)
		if len(v) > snmpMaxValue {
			v = v[:snmpMaxValue]
		}
		if err := add(enterprise+".1."+strconv.Itoa(o.n)+".0", snmpOctets([]byte(v))); err != nil {
			return nil, err
		}
	}
	body := bytes.Join([][]byte{snmpInt(int64(requestID)), snmpInt(0), snmpInt(0), snmpSeq(vbs...)}, nil)
	return snmpTLV(0xa7, body), nil
}

func snmpRequestID() int32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return int32(binary.BigEndian.Uint32(b[:]) & 0x7fffffff)
}

// snmpV2cMessage wraps a PDU in an SNMPv2c message.
func snmpV2cMessage(community string, pdu []byte) []byte {
	return snmpSeq(snmpInt(1), snmpOctets([]byte(community)), pdu)
}

// --- SNMPv3 user-based security --------------------------------------------

func snmpHash(auth string) func() hash.Hash {
	if auth == snmpAuthSHA {
		return sha1.New
	}
	return sha256.New
}

// snmpAuthParamLen is the length of the MAC in msgAuthenticationParameters.
func snmpAuthParamLen(auth string) int {
	if auth == snmpAuthSHA {
		return 12
	}
	return 24
}

// snmpLocalizeKey turns a password into a key localized to an engine ID
// (RFC 3414 A.2, RFC 7860 for SHA-256).
func snmpLocalizeKey(auth, password string, engineID []byte) []byte {
	h := snmpHash(auth)()
	p := []byte(password)
	buf := make([]byte, 64)
	for count, i := 0, 0; count < 1048576; count += 64 {
		for j := range buf {
			buf[j] = p[i%len(p)]
			i++
		}
		h.Write(buf)
	}
	ku := h.Sum(nil)
	h = snmpHash(auth)()
	h.Write(ku)
	h.Write(engineID)
	h.Write(ku)
	return h.Sum(nil)
}

// snmpEngineClock is the engine boots and time the traps carry: boots stays
// 1 and the time counts seconds since 2020, so it only grows.
func snmpEngineClock(now time.Time) (int64, int64) {
	return 1, int64(now.Sub(snmpEngineTimeBase) / time.Second)
}

// snmpV3Message builds an SNMPv3 trap message signed (and, with AES,
// encrypted) for the channel's user.
func snmpV3Message(c alChannel, sec alSecrets, pdu []byte, now time.Time) ([]byte, error) {
	engineID, err := hex.DecodeString(c.EngineID)
	if err != nil || len(engineID) < 5 {
		return nil, errors.New("the engine ID is not valid")
	}
	if len(sec.AuthKey) < 8 {
		return nil, errors.New("the authentication password is shorter than 8 characters")
	}
	boots, etime := snmpEngineClock(now)
	authKey := snmpLocalizeKey(c.SNMPAuth, sec.AuthKey, engineID)
	scoped := snmpSeq(snmpOctets(engineID), snmpOctets(nil), pdu)
	flags := byte(0x01)
	privParams := []byte{}
	msgData := scoped
	if c.SNMPPriv == snmpPrivAES {
		if len(sec.PrivKey) < 8 {
			return nil, errors.New("the encryption password is shorter than 8 characters")
		}
		flags |= 0x02
		privKey := snmpLocalizeKey(c.SNMPAuth, sec.PrivKey, engineID)[:16]
		salt := make([]byte, 8)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
		enc, err := snmpAESCrypt(privKey, boots, etime, salt, scoped, true)
		if err != nil {
			return nil, err
		}
		privParams = salt
		msgData = snmpOctets(enc)
	}
	// A random marker stands in for the MAC so its place can be found.
	marker := make([]byte, snmpAuthParamLen(c.SNMPAuth))
	if _, err := rand.Read(marker); err != nil {
		return nil, err
	}
	usm := snmpSeq(snmpOctets(engineID), snmpInt(boots), snmpInt(etime), snmpOctets([]byte(c.User)), snmpOctets(marker), snmpOctets(privParams))
	global := snmpSeq(snmpInt(int64(snmpRequestID())), snmpInt(65507), snmpOctets([]byte{flags}), snmpInt(3))
	msg := snmpSeq(snmpInt(3), global, snmpOctets(usm), msgData)
	at := bytes.Index(msg, marker)
	if at < 0 {
		return nil, errors.New("the message could not be signed")
	}
	copy(msg[at:], make([]byte, len(marker)))
	mac := hmac.New(snmpHash(c.SNMPAuth), authKey)
	mac.Write(msg)
	copy(msg[at:], mac.Sum(nil)[:len(marker)])
	return msg, nil
}

// snmpAESCrypt is AES-128 in CFB mode with the RFC 3826 IV.
func snmpAESCrypt(key []byte, boots, etime int64, salt, data []byte, encrypt bool) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, 16)
	binary.BigEndian.PutUint32(iv, uint32(boots))
	binary.BigEndian.PutUint32(iv[4:], uint32(etime))
	copy(iv[8:], salt)
	out := make([]byte, len(data))
	if encrypt {
		cipher.NewCFBEncrypter(block, iv).XORKeyStream(out, data)
	} else {
		cipher.NewCFBDecrypter(block, iv).XORKeyStream(out, data)
	}
	return out, nil
}

// snmpMessages builds one message per event.
func snmpMessages(c alChannel, sec alSecrets, events []alEvent, computer string, now time.Time) ([][]byte, error) {
	out := [][]byte{}
	for _, e := range events {
		pdu, err := snmpTrapPDU(c, e, computer, snmpRequestID())
		if err != nil {
			return nil, err
		}
		if c.SNMPVersion == snmpV3 {
			msg, err := snmpV3Message(c, sec, pdu, now)
			if err != nil {
				return nil, err
			}
			out = append(out, msg)
		} else {
			if sec.Community == "" {
				return nil, errors.New("no community string is set")
			}
			out = append(out, snmpV2cMessage(sec.Community, pdu))
		}
	}
	return out, nil
}

// sendSNMP sends one trap per event over UDP.
func (s *alNetSender) sendSNMP(ctx context.Context, c alChannel, sec alSecrets, events []alEvent) error {
	msgs, err := snmpMessages(c, sec, events, s.Computer, time.Now())
	if err != nil {
		return err
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "udp", net.JoinHostPort(c.Host, strconv.Itoa(c.Port)))
	if err != nil {
		return fmt.Errorf("the monitoring system's address could not be reached: %s", alScrubError(err))
	}
	defer conn.Close()
	for _, m := range msgs {
		if len(m) > 65000 {
			return errors.New("a trap is too large to send")
		}
		if _, err := conn.Write(m); err != nil {
			return fmt.Errorf("the trap could not be sent: %s", alScrubError(err))
		}
	}
	return nil
}
