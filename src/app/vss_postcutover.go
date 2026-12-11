package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

type vssApplyRequest struct {
	Target         string             `json:"target,omitempty"`
	User           string             `json:"user,omitempty"`
	Password       string             `json:"password,omitempty"`
	SetCaps        []vssApplyCapSpec  `json:"setCaps,omitempty"`
	CreateTasks    []vssApplyTaskSpec `json:"createTasks,omitempty"`
	DisableOrphans []string           `json:"disableOrphans,omitempty"`
	ConfirmText    string             `json:"confirmText,omitempty"`
	Confirm        bool               `json:"confirm,omitempty"`
}

type vssApplyCapSpec struct {
	Letter      string `json:"letter,omitempty"`
	VolumeGUID  string `json:"volumeGuid,omitempty"`
	MaxBytes    int64  `json:"maxBytes"`
	VolumeTotal int64  `json:"volumeTotal,omitempty"`
}

type vssApplyTaskSpec struct {
	Letter     string `json:"letter,omitempty"`
	VolumeGUID string `json:"volumeGuid,omitempty"`
	SourceXML  string `json:"sourceXml,omitempty"`
}

type vssApplyResult struct {
	Computer        string   `json:"computer,omitempty"`
	CapsApplied     []string `json:"capsApplied,omitempty"`
	TasksRegistered []string `json:"tasksRegistered,omitempty"`
	OrphansDisabled []string `json:"orphansDisabled,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

var (
	vssXMLUriRe      = regexp.MustCompile(`(?is)<URI>.*?</URI>\s*`)
	vssXMLSettingsRe = regexp.MustCompile(`(?is)<Settings\b[^>]*>.*?</Settings>`)
	vssXMLEnabledRe  = regexp.MustCompile(`(?is)<Enabled>\s*(?:true|false)\s*</Enabled>`)
)

func vssTaskNameForVolumeGUID(guid string) string {
	id := vssVolumeGUIDID(guid)
	if id == "" {
		return ""
	}
	return "ShadowCopyVolume{" + strings.ToLower(id) + "}"
}

// vssBuildTaskXML builds Task Scheduler 1.2 XML bound to the target volume's
// canonical GUID, preserving trigger schedules from sourceXML when available.
func vssBuildTaskXML(targetGUID, sourceXML string) (string, error) {
	canon := vssCanonicalVolumeGUID(targetGUID)
	if canon == "" {
		return "", errors.New("a valid Windows volume ID is required for the shadow copy schedule")
	}
	trimmed := strings.TrimSpace(sourceXML)
	if trimmed != "" && strings.Contains(strings.ToLower(trimmed), "vssadmin") {
		rewritten := vssForArgPattern.ReplaceAllString(trimmed, "/For="+canon)
		if !vssForArgPattern.MatchString(trimmed) {
			rewritten = ""
		}
		if rewritten != "" {
			rewritten = vssXMLUriRe.ReplaceAllString(rewritten, "")
			rewritten = vssXMLSettingsRe.ReplaceAllStringFunc(rewritten, func(block string) string {
				if vssXMLEnabledRe.MatchString(block) {
					return vssXMLEnabledRe.ReplaceAllString(block, "<Enabled>true</Enabled>")
				}
				return block
			})
			// Keep encoding compatible with COM BSTR input.
			rewritten = vssXMLDeclEncPattern.ReplaceAllString(rewritten, `<?xml version="1.0" encoding="UTF-16"?>`)
			if _, ok := vssParseScheduleTaskXML(vssTaskNameForVolumeGUID(canon), rewritten); ok {
				return rewritten, nil
			}
		}
	}
	return vssDefaultTaskXML(canon), nil
}

func vssDefaultTaskXML(canonVolumeGUID string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Author>NT AUTHORITY\SYSTEM</Author>
    <Description>Creates scheduled Windows shadow copies for Previous Versions.</Description>
  </RegistrationInfo>
  <Triggers>
    <CalendarTrigger>
      <StartBoundary>2020-01-01T07:00:00</StartBoundary>
      <Enabled>true</Enabled>
      <ScheduleByWeek>
        <DaysOfWeek>
          <Monday />
          <Tuesday />
          <Wednesday />
          <Thursday />
          <Friday />
        </DaysOfWeek>
        <WeeksInterval>1</WeeksInterval>
      </ScheduleByWeek>
    </CalendarTrigger>
    <CalendarTrigger>
      <StartBoundary>2020-01-01T12:00:00</StartBoundary>
      <Enabled>true</Enabled>
      <ScheduleByWeek>
        <DaysOfWeek>
          <Monday />
          <Tuesday />
          <Wednesday />
          <Thursday />
          <Friday />
        </DaysOfWeek>
        <WeeksInterval>1</WeeksInterval>
      </ScheduleByWeek>
    </CalendarTrigger>
  </Triggers>
  <Principals>
    <Principal id="LocalSystem">
      <UserId>S-1-5-18</UserId>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>false</AllowHardTerminate>
    <StartWhenAvailable>false</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>true</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="LocalSystem">
    <Exec>
      <Command>%systemroot%\system32\vssadmin.exe</Command>
      <Arguments>Create Shadow /AutoRetry=15 /For=` + canonVolumeGUID + `</Arguments>
    </Exec>
  </Actions>
</Task>`
}

func vssValidateApplyRequest(req *vssApplyRequest, expectedServer string) error {
	if req == nil {
		return errors.New("no shadow copy changes were requested")
	}
	if len(req.SetCaps) == 0 && len(req.CreateTasks) == 0 && len(req.DisableOrphans) == 0 {
		return errors.New("select at least one shadow storage cap or schedule update to apply")
	}
	confirmText := strings.TrimSpace(req.ConfirmText)
	if confirmText != "" {
		exp := strings.TrimSpace(asHostOf(expectedServer))
		if exp == "" {
			exp = strings.TrimSpace(asHostOf(req.Target))
		}
		if exp == "" || !ffSameServer(confirmText, exp) {
			return fmt.Errorf("type %s to confirm changing shadow copy settings", exp)
		}
	} else if !req.Confirm {
		return errors.New("confirm before changing shadow copy settings")
	}
	for _, c := range req.SetCaps {
		if vssDriveLetterUpper(c.Letter) == "" && vssCanonicalVolumeGUID(c.VolumeGUID) == "" {
			return errors.New("each shadow storage cap needs a drive letter or volume ID")
		}
		if _, err := vssNormalizeCapBytes(c.MaxBytes, c.VolumeTotal); err != nil {
			return err
		}
	}
	for _, t := range req.CreateTasks {
		if vssDriveLetterUpper(t.Letter) == "" && vssCanonicalVolumeGUID(t.VolumeGUID) == "" {
			return errors.New("each shadow copy schedule needs a drive letter or volume ID")
		}
		if strings.TrimSpace(t.SourceXML) != "" {
			if _, ok := vssParseScheduleTaskXML("ShadowCopyVolume{00000000-0000-0000-0000-000000000000}", t.SourceXML); !ok {
				return errors.New("the saved shadow copy schedule definition is not valid Task Scheduler XML")
			}
		}
	}
	for _, name := range req.DisableOrphans {
		if !vssTaskNamePattern.MatchString(strings.TrimSpace(name)) {
			return fmt.Errorf("only ShadowCopyVolume tasks can be disabled (%q refused)", name)
		}
	}
	return nil
}
