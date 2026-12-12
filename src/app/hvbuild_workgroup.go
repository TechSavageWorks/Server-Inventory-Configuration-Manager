package main

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// A new node that is not in the domain yet (rule 189): Windows was just
// installed, it has a WIN-... name in a workgroup and answers on a
// temporary address. Read nodes reaches it by that IPv4 address with a
// local account over WinRM (NTLM, the only sign-in a workgroup computer
// takes), which needs the address in this computer's WinRM TrustedHosts
// list; the per-node step trustedhosts:<node> adds exactly that entry and
// untrust:<node> removes it after the join. The step domainjoin:<node> joins
// the domain under the plan's name; after its restart the node is read by
// its name again, over Kerberos, and the plan stops using the address.
// Domain servers keep rule 185: they are never reached by address.

const (
	hvBuildTrustPrefix   = "trustedhosts:"
	hvBuildUntrustPrefix = "untrust:"
	hvBuildJoinPrefix    = "domainjoin:"
)

// hvBuildJoinDomainPattern is a DNS domain name.
var hvBuildJoinDomainPattern = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// hvBuildWorkgroupNodeOf returns the node a per-node workgroup step names.
func hvBuildWorkgroupNodeOf(id string) (prefix, node string) {
	for _, p := range []string{hvBuildTrustPrefix, hvBuildUntrustPrefix, hvBuildJoinPrefix} {
		if strings.HasPrefix(id, p) {
			return p, strings.TrimSpace(strings.TrimPrefix(id, p))
		}
	}
	return "", ""
}

// hvBuildReachAddress returns the node's temporary IPv4 address when it is
// reached by address (Reach set and the address valid), else "".
func hvBuildReachAddress(node hvBuildNode) string {
	ip := net.ParseIP(strings.TrimSpace(node.Reach))
	if ip == nil || ip.To4() == nil {
		return ""
	}
	return ip.To4().String()
}

// hvBuildCheckReach checks what the operator gave for a workgroup node.
func hvBuildCheckReach(plan hvBuildPlan, name, address, user string) error {
	if _, found := hvBuildNodeByName(plan, name); !found {
		return fmt.Errorf("%s is not a node of this plan", name)
	}
	ip := net.ParseIP(strings.TrimSpace(address))
	if ip == nil || ip.To4() == nil {
		return errors.New("type the node's IPv4 address, such as 192.0.2.34")
	}
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.To4()[0] == 169 && ip.To4()[1] == 254 {
		return errors.New("that address cannot reach another computer: type the node's own IPv4 address")
	}
	user = strings.TrimSpace(user)
	if user == "" || strings.ContainsAny(user, "\r\n\x00") || len(user) > 256 {
		return errors.New("type the node's local administrator account, such as .\\Administrator")
	}
	return nil
}

// hvBuildLocalUser turns a local account name into the form a workgroup
// computer takes from another computer: Administrator becomes
// <address>\Administrator; .\x and HOST\x are kept as typed with .\ turned
// into the address, because "." would name this computer on the way there.
func hvBuildLocalUser(address, user string) string {
	user = strings.TrimSpace(user)
	if strings.HasPrefix(user, `.\`) {
		return address + `\` + strings.TrimPrefix(user, `.\`)
	}
	if !strings.Contains(user, `\`) && !strings.Contains(user, "@") {
		return address + `\` + user
	}
	return user
}

// hvBuildReachFor decides how a node is reached now: by its temporary
// address with its local account while Read nodes has not found it in a
// domain, else by its name with the plan's account. inDomain is true once a
// read found the node in a domain.
func hvBuildReachFor(node hvBuildNode, inDomain, haveLocal bool) (target string, local bool) {
	address := hvBuildReachAddress(node)
	if address == "" || !haveLocal || inDomain {
		return node.Name, false
	}
	return address, true
}

// hvBuildJoinTarget is what the domain join step uses: the domain and the
// name the node gets. The name is the node's name in the plan, short part.
func hvBuildJoinTarget(node hvBuildNode, domain string) (name, dom string, err error) {
	dom = strings.ToLower(strings.TrimSpace(domain))
	if dom == "" || !hvBuildJoinDomainPattern.MatchString(dom) {
		return "", "", errors.New("type the domain the node joins, such as corp.example.com")
	}
	name = strings.TrimSpace(node.Name)
	if net.ParseIP(name) != nil {
		return "", "", errors.New("type the node's new Windows name in the plan first (it is read by its address now)")
	}
	short := strings.ToUpper(strings.Split(name, ".")[0])
	if !hvBuildNetBIOSPattern.MatchString(short) || strings.Trim(short, "0123456789") == "" {
		return "", "", fmt.Errorf("%s cannot be a Windows computer name: use 1 to 15 letters, digits and dashes, not only digits", short)
	}
	if strings.Contains(name, ".") && !strings.EqualFold(strings.SplitN(name, ".", 2)[1], dom) {
		return "", "", fmt.Errorf("%s is not in %s: give the node a name in the domain it joins", name, dom)
	}
	return short, dom, nil
}

// hvBuildWorkgroupStep is the per-node step a workgroup id names.
func hvBuildWorkgroupStep(plan hvBuildPlan, id string) (hvBuildStepInfo, bool) {
	prefix, name := hvBuildWorkgroupNodeOf(id)
	if prefix == "" {
		return hvBuildStepInfo{}, false
	}
	node, found := hvBuildNodeByName(hvBuildActive(plan), name)
	if !found || node.Name == "" {
		return hvBuildStepInfo{}, false
	}
	address := hvBuildReachAddress(node)
	if prefix == hvBuildUntrustPrefix {
		address = hvBuildUntrustAddress(node)
	}
	step := hvBuildStepInfo{ID: prefix + node.Name}
	switch prefix {
	case hvBuildTrustPrefix:
		step.Title = "Let this computer reach " + node.Name + " by its address"
		step.Detail = "Adds only " + address + " to this computer's WinRM TrustedHosts list, so PowerShell remoting can sign in to the node with its local account before it is in the domain. Nothing else in the list changes; the entry is removed again after the join."
		step.Where = hvWhereHere
	case hvBuildUntrustPrefix:
		step.Title = "Remove " + node.Name + "'s address from TrustedHosts"
		step.Detail = "Removes only " + address + " from this computer's WinRM TrustedHosts list. Other entries stay."
		step.Where = hvWhereHere
	case hvBuildJoinPrefix:
		short, dom, err := hvBuildJoinTarget(node, node.JoinDomain)
		step.Title = "Join " + node.Name + " to the domain"
		step.Detail = "Checks that the node finds a domain controller in DNS, that its name is free in the domain and that its clock is within 5 minutes of the domain's, then joins " + dom + " as " + short + " with the domain account you give, and restarts it. It is read again by its name afterwards."
		step.Where = hvWhereEach
		if err != nil {
			step.Missing = err.Error()
		}
	}
	if address == "" && prefix != hvBuildJoinPrefix {
		step.Missing = "Give " + node.Name + "'s temporary IPv4 address under Read nodes first."
	}
	return step, true
}

// hvBuildTrustScript adds exactly one address to this computer's WinRM
// TrustedHosts list, keeping every other entry; it reads the list first.
func hvBuildTrustScript(address string) string {
	return fmt.Sprintf(`
$address = %s
$item = Get-Item -Path WSMan:\localhost\Client\TrustedHosts -ErrorAction Stop
$list = @(([string]$item.Value).Split(',') | ForEach-Object { $_.Trim() } | Where-Object { $_ })
if ($list -contains '*') { Met 'TrustedHosts already trusts every computer (*). Nothing to change.' }
elseif ($list -contains $address) { Met ($address + ' is already in TrustedHosts. Nothing to change.') }
else {
    if ($list.Count -gt 0) { Note ('TrustedHosts keeps ' + ($list -join ', ') + '.') }
    Plan-Change ('Add ' + $address + ' to this computer''s WinRM TrustedHosts list') { param($a) Set-Item -Path WSMan:\localhost\Client\TrustedHosts -Value $a -Concatenate -Force } $address
}
`, vmPSQuote(address))
}

// hvBuildUntrustScript removes exactly one address from TrustedHosts.
func hvBuildUntrustScript(address string) string {
	return fmt.Sprintf(`
$address = %s
$item = Get-Item -Path WSMan:\localhost\Client\TrustedHosts -ErrorAction Stop
$list = @(([string]$item.Value).Split(',') | ForEach-Object { $_.Trim() } | Where-Object { $_ })
if (-not ($list -contains $address)) { Met ($address + ' is not in TrustedHosts. Nothing to change.') }
else {
    $keep = @($list | Where-Object { $_ -ne $address })
    Plan-Change ('Remove ' + $address + ' from this computer''s WinRM TrustedHosts list') { param($k) Set-Item -Path WSMan:\localhost\Client\TrustedHosts -Value ($k -join ',') -Force } $keep
}
`, vmPSQuote(address))
}

// hvBuildDomainJoinScript runs on the node (reached by its address). The
// domain account arrives only in $Secrets for this step and is used only
// for the name lookup and Add-Computer; nothing is saved on the node.
func hvBuildDomainJoinScript(name, domain string) string {
	return fmt.Sprintf(`
$name = %s
$domain = %s
$system = Get-WmiObject -Class Win32_ComputerSystem
if ($system.PartOfDomain -and [string]$system.Domain -eq $domain -and [string]$env:COMPUTERNAME -eq $name) { Met ('The node is already ' + $name + ' in ' + $domain + '. Nothing to change.') }
elseif ($system.PartOfDomain) { Block ('The node is already in the domain ' + [string]$system.Domain + ' as ' + [string]$env:COMPUTERNAME + '. Leave that domain by hand first if it should join ' + $domain + '.') }
else {
    $user = ''; $password = ''
    if ($Secrets) { $user = [string]$Secrets.joinUser; $password = [string]$Secrets.joinPassword }
    if (-not $user) { Block 'Give the domain account that may join computers to the domain.' }
    # A domain controller in DNS, through the node's own DNS servers.
    $dc = ''
    try {
        $srv = @(Resolve-DnsName -Name ('_ldap._tcp.dc._msdcs.' + $domain) -Type SRV -ErrorAction Stop | Where-Object { $_.Type -eq 'SRV' })
        if ($srv.Count -gt 0) { $dc = [string]($srv | Sort-Object Priority, Weight | Select-Object -First 1).NameTarget }
    } catch { }
    if (-not $dc) {
        $servers = @(Get-DnsClientServerAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue | ForEach-Object { $_.ServerAddresses } | Where-Object { $_ }) -join ', '
        Block ('The node finds no domain controller of ' + $domain + ' in DNS (_ldap._tcp.dc._msdcs.' + $domain + '). Its DNS servers are: ' + $servers + '. Give its management adapter the domain''s DNS servers.')
    } else {
        Note ('Domain controller found in DNS: ' + $dc + '.')
        if ($user) {
            # The name must be free: a computer object of that name would
            # belong to another server.
            try {
                $root = New-Object System.DirectoryServices.DirectoryEntry(('LDAP://' + $dc), $user, $password)
                $search = New-Object System.DirectoryServices.DirectorySearcher($root, ('(&(objectCategory=computer)(sAMAccountName=' + $name + '$))'))
                $found = $search.FindOne()
                if ($found) { Block ($name + ' already exists in ' + $domain + ' (' + [string]$found.Properties['distinguishedname'][0] + '). Remove or rename that computer account, or give the node another name.') }
                else { Note ($name + ' is free in ' + $domain + '.') }
            } catch { Block ('The domain account could not search ' + $domain + ': ' + $_.Exception.Message) }
        }
        # Kerberos needs the clocks within 5 minutes.
        try {
            $lines = @(& "$env:SystemRoot\System32\w32tm.exe" /stripchart /computer:$dc /samples:1 /dataonly 2>&1 | ForEach-Object { [string]$_ })
            $line = [string]($lines | Where-Object { $_ -match '[+-]\d+(\.\d+)?s' } | Select-Object -Last 1)
            if ($line -match '([+-]\d+(\.\d+)?)s') {
                $offset = [double]::Parse($Matches[1], [Globalization.CultureInfo]::InvariantCulture)
                if ([math]::Abs($offset) -gt 300) { Block ('The node''s clock is ' + [math]::Round([math]::Abs($offset)) + ' seconds off ' + $dc + '. Set its time and time zone, then preview again.') }
                else { Note ('The node''s clock is within ' + [math]::Ceiling([math]::Abs($offset)) + ' seconds of ' + $dc + '.') }
            } else { Note ('The clock offset to ' + $dc + ' could not be read; Windows will refuse the join if it is more than 5 minutes.') }
        } catch { Note ('The clock offset to ' + $dc + ' could not be read: ' + $_.Exception.Message) }
        Plan-Change ('Join ' + $domain + ' as ' + $name + ' and restart') { param($x)
            $secure = New-Object System.Security.SecureString
            foreach ($c in ([string]$x.p).ToCharArray()) { $secure.AppendChar($c) }
            $credential = New-Object System.Management.Automation.PSCredential([string]$x.u, $secure)
            if ([string]$env:COMPUTERNAME -eq $x.n) { Add-Computer -DomainName $x.d -Credential $credential -Force -ErrorAction Stop }
            else { Add-Computer -DomainName $x.d -NewName $x.n -Credential $credential -Force -ErrorAction Stop }
        } @{ d = $domain; n = $name; u = $user; p = $password }
        $state.restart = $true
    }
}
`, vmPSQuote(name), vmPSQuote(domain))
}

// hvBuildWorkgroupScript returns the step body for a workgroup step id.
func hvBuildWorkgroupScript(plan hvBuildPlan, id, computer string) (string, error) {
	prefix, name := hvBuildWorkgroupNodeOf(id)
	node, found := hvBuildNodeByName(hvBuildActive(plan), name)
	if !found {
		return "", errors.New("that node is not part of this plan")
	}
	address := hvBuildReachAddress(node)
	if prefix != hvBuildJoinPrefix && computer != hvBuildHere {
		return "", errors.New("this step runs on this computer")
	}
	switch prefix {
	case hvBuildTrustPrefix:
		if address == "" {
			return "", errors.New("the node has no temporary address")
		}
		return hvBuildPrelude + hvBuildTrustScript(address) + hvBuildEpilogue, nil
	case hvBuildUntrustPrefix:
		address = hvBuildUntrustAddress(node)
		if address == "" {
			return "", errors.New("the node has no temporary address")
		}
		return hvBuildPrelude + hvBuildUntrustScript(address) + hvBuildEpilogue, nil
	case hvBuildJoinPrefix:
		if !strings.EqualFold(computer, node.Name) {
			return "", fmt.Errorf("this step runs only on %s", node.Name)
		}
		short, dom, err := hvBuildJoinTarget(node, node.JoinDomain)
		if err != nil {
			return "", err
		}
		return hvBuildPrelude + hvBuildDomainJoinScript(short, dom) + hvBuildEpilogue, nil
	}
	return "", errors.New("that step is not part of this plan")
}

// hvBuildUntrustAddress is the address the untrust step removes: the one the
// trust step added (kept after the join clears Reach), else Reach.
func hvBuildUntrustAddress(node hvBuildNode) string {
	if ip := net.ParseIP(strings.TrimSpace(node.Trusted)); ip != nil && ip.To4() != nil {
		return ip.To4().String()
	}
	return hvBuildReachAddress(node)
}

// hvBuildCleanReach checks and tidies a node's workgroup fields (rule 189):
// an IPv4 address that is not loopback, link-local or multicast, a local
// account on one line, and a DNS domain. An empty value is fine.
func hvBuildCleanReach(node *hvBuildNode) error {
	node.Reach = strings.TrimSpace(node.Reach)
	node.LocalUser = strings.TrimSpace(node.LocalUser)
	node.JoinDomain = strings.ToLower(strings.TrimSpace(node.JoinDomain))
	node.Trusted = strings.TrimSpace(node.Trusted)
	for _, value := range []string{node.Reach, node.Trusted} {
		if value == "" {
			continue
		}
		if !hvBuildUsableIPv4(value) {
			return fmt.Errorf("%s is not an IPv4 address %s can be reached at", value, node.Name)
		}
	}
	if node.LocalUser != "" && (len(node.LocalUser) > 256 || strings.ContainsAny(node.LocalUser, "\x00\r\n\"@")) {
		return fmt.Errorf("the local account for %s is not valid", node.Name)
	}
	if node.JoinDomain != "" && !hvBuildJoinDomainPattern.MatchString(node.JoinDomain) {
		return fmt.Errorf("%s is not a domain name such as corp.example.com", node.JoinDomain)
	}
	return nil
}

func hvBuildUsableIPv4(value string) bool {
	ip := net.ParseIP(value)
	return ip != nil && ip.To4() != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsMulticast() && !ip.IsUnspecified()
}
