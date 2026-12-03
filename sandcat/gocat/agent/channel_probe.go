package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mitre/gocat/contact"
	"github.com/mitre/gocat/output"
)

type ChannelTestTask struct {
	TestID  string `json:"test_id"`
	Channel string `json:"channel"`
	Data    string `json:"data"`
}

var channelTestContacts = map[string]string{
	"http":      "HTTP",
	"cookie":    "Cookie",
	"session":   "Session",
	"jwt":       "JWT",
	"websocket": "WS",
}

func parseChannelTest(beacon map[string]interface{}) (ChannelTestTask, error) {
	var task ChannelTestTask
	raw, exists := beacon["channel_test"]
	if !exists || raw == nil {
		return task, nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return task, err
	}
	if err = json.Unmarshal(encoded, &task); err != nil {
		return task, err
	}
	if len(task.TestID) == 0 || len(task.TestID) > 80 || len(task.Data) == 0 || len(task.Data) > 344 {
		return task, fmt.Errorf("invalid channel test identifier or data length")
	}
	if _, ok := channelTestContacts[task.Channel]; !ok {
		return task, fmt.Errorf("unknown channel test: %s", task.Channel)
	}
	return task, nil
}

// RunChannelTest sends the test marker through the requested contact while
// leaving the normal beacon contact selected for the next instruction.
func (a *Agent) RunChannelTest(beacon map[string]interface{}) {
	task, err := parseChannelTest(beacon)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Invalid channel test: %v", err))
		return
	}
	if task.TestID == "" {
		return
	}

	name := channelTestContacts[task.Channel]
	selected := contact.CommunicationChannels[name]
	if selected == nil {
		output.VerbosePrint(fmt.Sprintf("[-] Channel test contact %s unavailable", name))
		return
	}
	if selected != a.beaconContact {
		address := strings.TrimRight(a.upstreamDestAddr, "/")
		if task.Channel == "websocket" {
			address = strings.Replace(strings.Replace(address, "https://", "wss://", 1), "http://", "ws://", 1)
		} else {
			address = strings.Replace(strings.Replace(address, "wss://", "https://", 1), "ws://", "http://", 1)
		}
		selected.SetUpstreamDestAddr(address)
		valid, _ := selected.C2RequirementsMet(a.GetFullProfile(), a.channelTestConfig)
		if !valid {
			output.VerbosePrint(fmt.Sprintf("[-] Channel test %s could not connect", task.Channel))
			return
		}
		if closer, ok := selected.(interface{ Close() error }); ok {
			defer closer.Close()
		}
	}
	profile := a.GetBeaconProfile()
	profile["contact"] = task.Channel
	profile["channel_test"] = map[string]string{"test_id": task.TestID, "data": task.Data}
	if selected.GetBeaconBytes(profile) == nil {
		output.VerbosePrint(fmt.Sprintf("[-] Channel test %s got no response", task.TestID))
		return
	}
	output.VerbosePrint(fmt.Sprintf("[+] Channel test %s submitted", task.TestID))
}
