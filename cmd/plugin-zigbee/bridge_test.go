package main

import (
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const h2Switch = "54ef4410004e5f6a/state"

func TestAvailabilityReasons(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2")
	b.feed("Wohnzimmer Schalter", `{"state":"ON","linkquality":90}`)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Available || st.Reported["on"] != true {
		t.Fatalf("state = %+v", st)
	}

	b.handleMessage(testBase+"/Wohnzimmer Schalter/availability", []byte(`{"state":"offline"}`), false)
	for _, id := range []string{h2Switch, "54ef4410004e5f6a/action", "54ef4410004e5f6a/linkquality"} {
		if st, _ := out.last(id); st.Avail != pluginsdk.Unavailable || st.Reason != pluginsdk.ReasonNoResponse || st.Reported != nil {
			t.Errorf("%s after offline = %+v", id, st)
		}
	}
	b.handleMessage(testBase+"/Wohnzimmer Schalter/availability", []byte(`{"state":"online"}`), false)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Available || st.Reason != "" || st.Reported["on"] != true {
		t.Errorf("after online = %+v (the last state returns)", st)
	}
	// The legacy plain-text form.
	b.handleMessage(testBase+"/Wohnzimmer Schalter/availability", []byte(`offline`), false)
	if st, _ := out.last(h2Switch); st.Reason != pluginsdk.ReasonNoResponse {
		t.Errorf("plain offline = %+v", st)
	}
	b.handleMessage(testBase+"/Wohnzimmer Schalter/availability", []byte(`online`), false)

	// Bridge offline beats everything and is reported for all.
	b.handleMessage(testBase+"/bridge/state", []byte(`{"state":"offline"}`), false)
	for _, id := range []string{h2Switch, "54ef4410004e5f6a/action"} {
		if st, _ := out.last(id); st.Avail != pluginsdk.Unavailable || st.Reason != pluginsdk.ReasonBridgeOffline {
			t.Errorf("%s with bridge offline = %+v", id, st)
		}
	}
	b.handleMessage(testBase+"/bridge/state", []byte(`{"state":"online"}`), false)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Available {
		t.Errorf("bridge back = %+v", st)
	}

	// MQTT disconnect.
	b.setConnected(false)
	if st, _ := out.last(h2Switch); st.Reason != pluginsdk.ReasonBridgeOffline {
		t.Errorf("disconnected = %+v", st)
	}
	b.setConnected(true)
	if st, _ := out.last(h2Switch); st.Reason != pluginsdk.ReasonBridgeOffline {
		t.Errorf("reconnected but bridge/state not seen yet must stay bridge_offline: %+v", st)
	}
	b.handleMessage(testBase+"/bridge/state", []byte(`{"state":"online"}`), true)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Available || st.Reported["on"] != true {
		t.Errorf("recovered = %+v", st)
	}
}

func TestLeftNetworkAndInterviewFailed(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2", "ikea_inspelning")
	b.handleMessage(testBase+"/bridge/event",
		[]byte(`{"type":"device_leave","data":{"friendly_name":"Wohnzimmer Schalter","ieee_address":"0x54ef4410004e5f6a"}}`), false)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Unavailable || st.Reason != pluginsdk.ReasonLeftNetwork {
		t.Errorf("after leave = %+v", st)
	}
	// Removed from the device list: also left the network, the device stays known.
	b.handleMessage(testBase+"/bridge/devices", devicesPayload(t, "aqara_h2"), false)
	if st, _ := out.last("943469fffe123456/state"); st.Reason != pluginsdk.ReasonLeftNetwork {
		t.Errorf("gone from the list = %+v", st)
	}
	// Rejoin: back in the list.
	b.handleMessage(testBase+"/bridge/devices", devicesPayload(t, "aqara_h2", "ikea_inspelning"), false)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Available {
		t.Errorf("rejoined = %+v", st)
	}
	if st, _ := out.last("943469fffe123456/state"); st.Avail != pluginsdk.Available {
		t.Errorf("rejoined = %+v", st)
	}
	if out.upserts() != 2 {
		t.Errorf("%d upserts, want 2 (rejoining reports nothing new)", out.upserts())
	}

	b.handleMessage(testBase+"/bridge/event",
		[]byte(`{"type":"device_interview","data":{"friendly_name":"Wohnzimmer Schalter","ieee_address":"0x54ef4410004e5f6a","status":"failed"}}`), false)
	if st, _ := out.last(h2Switch); st.Reason != pluginsdk.ReasonInterviewFailed {
		t.Errorf("interview failed = %+v", st)
	}
	b.handleMessage(testBase+"/bridge/event",
		[]byte(`{"type":"device_interview","data":{"ieee_address":"0x54ef4410004e5f6a","status":"successful"}}`), false)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Available {
		t.Errorf("interview ok = %+v", st)
	}
}

func TestInterviewFailedFromDeviceList(t *testing.T) {
	b, out, _ := newTestBridge(t)
	payload := `[{"ieee_address":"0x00ff00ff00ff00ff","friendly_name":"broken","type":"EndDevice","interview_state":"FAILED","supported":false,"definition":null}]`
	b.handleMessage(testBase+"/bridge/devices", []byte(payload), false)
	if st, _ := out.last("00ff00ff00ff00ff/generic"); st.Avail != pluginsdk.Unavailable || st.Reason != pluginsdk.ReasonInterviewFailed {
		t.Errorf("state = %+v", st)
	}
}

func TestMapInterviewingDevice(t *testing.T) {
	b, out, _ := newTestBridge(t)
	b.handleMessage(testBase+"/bridge/devices", devicesPayload(t, "interviewing_device"), true)
	if out.upserts() != 0 {
		t.Fatalf("a device without definition that is still interviewing was reported: %+v", out.devices)
	}
	// The definition arrives: reported once.
	done := `[{"ieee_address":"0x00ff00ff00ff00ff","friendly_name":"Neu","type":"EndDevice","interview_state":"SUCCESSFUL","supported":true,
	  "definition":{"model":"X1","vendor":"Acme","exposes":[{"type":"numeric","name":"temperature","property":"temperature","access":1,"unit":"°C"}]}}]`
	b.handleMessage(testBase+"/bridge/devices", []byte(done), false)
	if out.upserts() != 1 || out.devices[0].ExternalID != "00ff00ff00ff00ff" || out.devices[0].Name != "Neu" {
		t.Fatalf("devices = %+v", out.devices)
	}
	b.handleMessage(testBase+"/bridge/devices", []byte(done), false)
	b.handleMessage(testBase+"/bridge/devices", []byte(done), false)
	if out.upserts() != 1 {
		t.Errorf("%d upserts after the same list again, want 1 (no duplicate)", out.upserts())
	}
	b.feed("Neu", `{"temperature":19.5}`)
	if st, _ := out.last("00ff00ff00ff00ff/temperature"); st.Reported["value"] != 19.5 {
		t.Errorf("state = %+v", st)
	}
	// Renaming changes the device (and the topic the state comes on).
	renamed := `[{"ieee_address":"0x00ff00ff00ff00ff","friendly_name":"Bad","type":"EndDevice","interview_state":"SUCCESSFUL","supported":true,
	  "definition":{"model":"X1","vendor":"Acme","exposes":[{"type":"numeric","name":"temperature","property":"temperature","access":1,"unit":"°C"}]}}]`
	b.handleMessage(testBase+"/bridge/devices", []byte(renamed), false)
	if out.upserts() != 2 || out.devices[1].Name != "Bad" {
		t.Fatalf("devices = %+v", out.devices)
	}
	b.feed("Bad", `{"temperature":20.5}`)
	if st, _ := out.last("00ff00ff00ff00ff/temperature"); st.Reported["value"] != 20.5 {
		t.Errorf("state after rename = %+v", st)
	}
}

func TestRetainedMessagesInAnyOrder(t *testing.T) {
	b, out, _ := newTestBridge(t)
	// Availability and state arrive before bridge/devices.
	b.handleMessage(testBase+"/Wohnzimmer Schalter/availability", []byte(`{"state":"offline"}`), true)
	b.handleMessage(testBase+"/Wohnzimmer Schalter", []byte(`{"state":"ON"}`), true)
	b.handleMessage(testBase+"/bridge/devices", devicesPayload(t, "aqara_h2"), true)
	if st, _ := out.last(h2Switch); st.Reason != pluginsdk.ReasonNoResponse {
		t.Errorf("state = %+v, want the early availability applied", st)
	}
	b.handleMessage(testBase+"/Wohnzimmer Schalter/availability", []byte(`{"state":"online"}`), false)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Available || st.Reported["on"] != true {
		t.Errorf("state = %+v, want the early state applied", st)
	}
}

func TestDevicesAvailabilityUnknownBeforeBridgeState(t *testing.T) {
	out, pub := &recSink{}, &pubRec{}
	b := newBridge(out, pub, time.Now())
	b.configure(testBase, levelControl)
	b.setConnected(true)
	b.handleMessage(testBase+"/bridge/devices", devicesPayload(t, "aqara_h2"), true)
	if len(out.states) != 0 {
		t.Errorf("states reported before bridge/state: %+v", out.states)
	}
	b.handleMessage(testBase+"/bridge/state", []byte(`online`), true)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Available {
		t.Errorf("state = %+v", st)
	}
}

// Zigbee2MQTT sends partial, unknown or broken payloads: nothing may crash
// and the valid parts still count.
func TestGarbagePayloads(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2")
	for _, p := range []string{`null`, `[]`, `{}`, `"x"`, `42`, `[1,2,3]`, `{"state":5}`, `{"state":null,"linkquality":"high"}`,
		`{"action":5}`, `{"action":null}`, `not json`, `{"color":"red"}`, `{"brightness":{"a":1}}`} {
		b.handleMessage(testBase+"/Wohnzimmer Schalter", []byte(p), false)
		b.handleMessage(testBase+"/Wohnzimmer Schalter/availability", []byte(p), false)
		b.handleMessage(testBase+"/bridge/devices", []byte(p), false)
		b.handleMessage(testBase+"/bridge/event", []byte(p), false)
		b.handleMessage(testBase+"/bridge/state", []byte(p), false)
		b.handleMessage(testBase+"/Gruppe", []byte(p), false)
		b.handleMessage("other/"+p, []byte(p), false)
	}
	b.handleMessage(testBase+"/bridge/devices",
		[]byte(`[{"ieee_address":5},{"ieee_address":"0xAB","friendly_name":7},{"ieee_address":"0x1122334455667788","friendly_name":"ok","definition":{"exposes":"nope"}},null]`), false)
	b.feed("Wohnzimmer Schalter", `{"state":"OFF"}`)
	if st, _ := out.last(h2Switch); st.Reported["on"] != false || st.Avail != pluginsdk.Available {
		t.Errorf("state = %+v", st)
	}
}

func TestSetAndGetTopicsAreIgnored(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2")
	n := out.mark()
	b.handleMessage(testBase+"/Wohnzimmer Schalter/set", []byte(`{"state":"ON"}`), false)
	b.handleMessage(testBase+"/Wohnzimmer Schalter/get", []byte(`{"state":""}`), false)
	if got := out.after(n); len(got) != 0 {
		t.Errorf("reported %+v", got)
	}
}

func TestCoordinatorOffline(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2")
	b.feed("Wohnzimmer Schalter", `{"state":"ON"}`)
	b.setCoordinatorOffline(true)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Unavailable || st.Reason != pluginsdk.ReasonCoordinatorOffline {
		t.Errorf("state = %+v", st)
	}
	b.setCoordinatorOffline(false)
	if st, _ := out.last(h2Switch); st.Avail != pluginsdk.Available {
		t.Errorf("state after recovery = %+v", st)
	}
}

// Group state topics (<base>/<group>) look like device topics but never
// get a device: they must not be kept as pending payloads.
func TestGroupTopicsNotKept(t *testing.T) {
	b, _, _ := newTestBridge(t)
	b.feed("Wohnzimmer Lampen", `{"state":"ON"}`) // before bridge/groups: kept like any unknown name
	b.handleMessage(testBase+"/bridge/groups", []byte(`[{"id":1,"friendly_name":"Wohnzimmer Lampen","members":[]}]`), true)
	b.feed("Wohnzimmer Lampen", `{"state":"OFF"}`)
	b.handleMessage(testBase+"/Wohnzimmer Lampen/availability", []byte(`online`), false)
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.pendingPayload) != 0 || len(b.pendingAvail) != 0 {
		t.Fatalf("pending = %v / %v", b.pendingPayload, b.pendingAvail)
	}
}
