// Package pluginsdk is the Go SDK for smarthome plugins.
//
// A plugin is a separate process started by the core. The core passes three
// environment variables:
//
//	SMARTHOME_PLUGIN_SOCKET  Unix socket of the core to dial
//	SMARTHOME_PLUGIN_DATA    the plugin's private data directory
//	SMARTHOME_PLUGIN_ID      the plugin ID from plugin.yaml
//
// A plugin implements Handler and calls Run from main:
//
//	func main() { pluginsdk.Run("simulator", &handler{}) }
//
// Run connects, says Hello, receives the configuration and calls
// Handler.Start. Start reports the devices (Client.UpsertDevice) and their
// states (Client.State) and returns once the plugin is set up; long-running
// work goes into goroutines bound to the context. Run sends Ready after Start
// returned, unless Start called Client.Ready itself. The core sends commands,
// actions, snapshot and stream requests only after Ready. If the plugin does not
// report Ready within 30 seconds, or exits, the core restarts it with
// exponential backoff (1 s up to 5 min).
//
// Command, Action and Snapshot run each in their own goroutine; the core
// waits 10 seconds for the answer. A plugin with live video cameras also
// implements Streamer (optional; without it stream requests are answered
// "unsupported") and returns a StreamSource the core pulls from. Return an *Error (see Errorf) to give the
// core an error code; ErrUnavailable says the device cannot be reached.
// A plugin that is a source of tasks or calendar events declares provides:
// [tasks] and/or [calendar] in plugin.yaml and implements TaskProvider and/or
// CalendarProvider (optional; without them provider requests are answered
// "unsupported"). It tells the core about changes with Client.ProviderChanged;
// the core also asks on its own (about every five minutes).
// ConfigChanged runs in the receive loop and must not block for long.
//
// # Home location
//
// A plugin that needs to know where the home is (sun, weather) declares
// needs: [location] in plugin.yaml. Client.Location then returns the home's
// latitude, longitude and time zone as configured under Einstellungen, ok is
// false while no location is set. A plugin that also implements
// LocationHandler is called when the location changes (Client.Location
// already returns the new value). Plugins without the need never receive
// the location: Client.Location reports ok = false for them.
//
// # Devices
//
// Device and Capability mirror the core's device model. ExternalID values
// are the plugin's own stable IDs; the core maps them to its IDs. A device is
// always reported with all its capabilities: capabilities left out are
// removed. Capability.Type is one of the Type constants and cannot change
// for a capability; Identifiers (mac, ieee, serial, matter, name, ip) let the
// core recognize the same physical device across plugins.
//
// # State keys
//
// Client.State reports the state of a capability as a JSON object. The core
// confirms a command by comparing the state it expects with the reported
// one: every expected key must be present with an equal value (numbers
// compare numerically, extra keys are ignored). Plugins must therefore use
// these keys, or commands stay "pending" until they time out as unconfirmed:
//
//	key                 type     capability types / commands
//	on                  bool     switch, light, fan, media_player: turn_on, turn_off, toggle
//	locked              bool     lock: lock, unlock
//	brightness          number   light: set_brightness (0–100)
//	color_temp          number   light: set_color_temp (Kelvin)
//	color               string   light: set_color ("#rrggbb")
//	position            number   cover: set_position (0–100)
//	mode                string   alarm: arm_home, arm_away, arm_night, disarm
//	                             (armed_home | armed_away | armed_night | disarmed);
//	                             climate: set_mode
//	target_temperature  number   climate: set_target_temperature
//	percentage          number   fan: set_percentage (0–100)
//	value               number   number: set_value
//	option              string   select: select_option
//	volume              number   media_player: set_volume (0–100)
//	muted               bool     media_player: mute {muted}
//	source              string   media_player: select_source {source}
//	shuffle             bool     media_player: shuffle {shuffle}
//	repeat              string   media_player: repeat {mode} (off | all | one)
//	value               string   text: set_value {value}
//	event               string   event: no commands; EventPress, EventDoublePress, … or a
//	                             vendor name, passed through unchanged
//	seq                 number   event: increases with every occurrence, so the same
//	                             event twice in a row is told apart
//
// # Security relevant capabilities
//
// Locks, alarms and cameras are always security relevant: every command
// needs an explicit confirmation in the UI and is audited as such. Another
// capability that acts on physical security (a door release modelled as a
// button) asks for the same with Attributes["security_relevant"] = true when
// it is created; an admin can change it afterwards.
//
// # Silent values (health: "meldet sich nicht mehr")
//
// The core warns when a sensor has not reported for 6 hours (default). An
// admin can set another limit per capability (stale_after_seconds, 0 removes
// it; not declared by the plugin). A plugin that reports only changes and
// has values that hardly ever change (OS, kernel, total memory) declares
// them with Attributes["report_on_change"] = true (default: not set, every
// sensor is judged on its own). Such a sensor counts as alive as long as
// the same plugin keeps reporting other, undeclared values of the same
// device; it is still reported when the whole device falls silent. Only
// plain sensors qualify, and a capability with its own stale_after is
// always judged on its own.
//
//	pluginsdk.Capability{Key: "kernel", Type: pluginsdk.TypeSensor,
//		Attributes: map[string]any{"report_on_change": true}}
//
// # Device page: groups and featured values
//
// The administration's device page shows the main functions (vacuum, climate,
// light, media player, cover, fan, alarm, camera, water heater) as a bar on
// top and every other capability as a slim row in a box. Two optional
// attributes shape it:
//
//   - "group" (string, in the system language, Client.Locale): names the box
//     the capability belongs to, e.g. "Cleaning" or "Station". Surrounding
//     spaces are trimmed, at most 40 characters count; an empty or non-text
//     value is ignored. Boxes of a plugin appear in the order their first
//     capability is reported; capabilities without a group land in the
//     built-in boxes (settings, switches, actions, sensors).
//   - "featured" (bool): shows the value additionally as a chip next to the
//     main function ("Error  Mop pad too wet"). Batteries (sensor with
//     DisplayHint "battery") are shown there without it. The capability stays
//     a row in its box.
//   - "device_type" (text): names what the device is where no capability
//     says so (a 3D printer has a lamp, a camera and many readings, but is
//     none of them). Known: "printer". Set it on one capability; without it
//     the device type follows the main capability.
//
// A chip is highlighted as a warning when the reported state of its
// capability contains "problem": true. The plugin sets the key when the
// current value is a problem (e.g. an error other than "no error"); without
// the key the chip stays neutral.
//
//	pluginsdk.Capability{Key: "error", Type: pluginsdk.TypeSensor,
//		Attributes: map[string]any{"group": "Cleaning", "featured": true}}
//	// reported: map[string]any{"value": "mop_pad_wet", "problem": true}
//
// # Media players and text
//
// A media player always accepts turn_on, turn_off, play, pause, next,
// previous and set_volume. Its further commands are offered only when the
// capability lists them in the attribute "supported_commands" (an array of
// strings): mute {muted: bool}, select_source {source: string}, shuffle
// {shuffle: bool}, repeat {mode: "off"|"all"|"one"}, play_media {id: string,
// kind?: string} and send_key {key: string}. Further attributes: "source_list"
// (array of source names), "media_list" (array of {id, name, kind}: playlists,
// channels, apps for play_media) and "keys" (the key names send_key accepts;
// the core rejects others; the web shows a remote control for up, down, left,
// right, select, back, home, menu, play_pause, volume_up, volume_down,
// channel_up and channel_down and a list for the rest). Besides the state keys
// above a media player may report media_title, media_artist, media_album,
// media_image_url (rendered only if https), position and duration (seconds).
//
// A capability of type TypeText is writable free text (command set_value
// {value: string}, state key "value"). Attributes: "min_length" (default 0),
// "max_length" (default 255, at most 1000) and "pattern" (a Go regexp the
// whole text must match, at most 200 bytes and 10 groups; an invalid pattern
// makes the core offer no command). Lengths count characters; control
// characters other than newline and tab are rejected. With the attribute
// mode "announce" (or DisplayHint "announce") the text is spoken or shown
// and not stored (a speaker's announcement): the core then expects no
// reported value as confirmation.
// With DisplayHint "time" the text is a time of day "HH:MM" (give it the
// pattern ^([01][0-9]|2[0-3]):[0-5][0-9]$): the core shows a time picker.
//
// A capability of type TypeVacuum reports its state under "state" as an
// identifier (cleaning, docked, returning, paused, idle, charging, error or
// the device's own, e.g. washing_paused). The core has texts for the common
// identifiers; texts for the others go into "value_labels" like for a text
// sensor. The operation (details dialog, large dashboard card) also uses
// capabilities of the same device found by their keys: "battery" (a sensor
// in percent), "charging" (binary_sensor), "error" (sensor, identifier with
// value_labels; "no_error" or "none" means none), "cleaning_time" (min) and
// "cleaned_area" (m²) (sensors), "locate" (a button), and the selects
// "suction", "water_volume", "cleaning_mode" and "mop_pad_humidity" (shown as
// segments); sensors whose key ends in "_life" are listed as wear parts.
// A robot that can clean single rooms reports them in the vacuum's attribute
// "rooms" (a list of {"id": "<A-Za-z0-9_.:->, "name": "Kitchen"}); the core
// then offers the command clean_rooms {rooms: "<id>,<id>"} (the chosen ids
// joined by commas).
//
// A binary_sensor with DisplayHint "presence" is a person: on = at home or
// online, off = away or offline.
//
// Commands without a predictable result (open, close, stop, press, play,
// next, …) expect no state; report what the device does anyway. Availability
// is separate from the value: report Unavailable with a nil value when a
// device cannot be reached, never "off". When the plugin disconnects, the
// core marks all its capabilities unavailable until they are reported again.
// StateWithReason adds why a capability is unavailable: ReasonNoResponse
// (no_response), ReasonLeftNetwork (left_network), ReasonBatteryEmpty
// (battery_empty), ReasonCoordinatorOffline (coordinator_offline),
// ReasonBridgeOffline (bridge_offline), ReasonInterviewFailed
// (interview_failed) or free text. The reason is cleared by the next
// Available report. Plugins that declare needs: [mqtt] get the broker URL and
// credentials from Client.MQTT. plugin.yaml may also set runtime: node (the
// executable is a script run with node), devices: [serial] (builtin plugins
// only: access to serial adapters) and mqtt_topics (topic prefixes of the
// MQTT account; the config key base_topic replaces the first).
//
// # Actions and pages
//
// plugin.yaml lists UI actions and pages with a min level: admin, control
// or view. view and control are plugin-wide, not device-scoped: the core
// checks the caller's highest level on any capability of the plugin. A
// user who may control a single device of the plugin may call every
// "min: control" action and open every "min: control" page; the action
// gets no caller identity and cannot narrow this down. Actions that read
// or change particular devices (or reveal anything about devices) should
// therefore require admin, unless whatever they do is acceptable for
// every user who can see or control any one of the plugin's devices.
//
// Pages of marketplace plugins run in a sandbox frame (see docs/betrieb.md).
// They use window.smarthome.pluginAction, .navigate, .t and
// .openExternal(url): the latter asks the user to confirm and then opens an
// https URL (no credentials, at most 2048 characters) in a new tab without
// access to the app, only as the reaction to a click or key press; it
// resolves with {opened: boolean}. A failed call rejects with an Error whose
// code property holds the error code (e.g. "plugin_<own code>"), if any.
//
// # OAuth
//
// A plugin that signs a user in with an OAuth service declares the admin
// action "oauth_callback" (ui.actions). The platform then serves
// GET /api/v1/plugins/<id>/oauth/callback for the signed-in administrator's
// browser: it forwards the query parameters code, state, error and
// error_description (plus redirect_uri, the address the browser used) as the
// JSON payload of that action and redirects the browser to a page of the
// plugin with ?oauth=ok or ?oauth=error&reason=<code>. The action answers
// {"ok": true|false, "error": "<code>", "page": "<page id>"} (all optional;
// an error answer or a failing action counts as failure). The plugin page
// asks the platform which address to register at the service with the action
// "oauth_redirect_uri" (answered by the platform itself, admin only): its
// result holds redirect_uri, source ("public_url" or "request"), usable (https,
// or localhost/127.0.0.1), hint ("no_public_url", "insecure_http",
// "ip_address", "invalid_host" or empty) and state. The request's own address
// is used only if apps.platform_url is unset and its host is a loopback name
// or listed in allowed_origins (otherwise redirect_uri is empty and hint is
// "invalid_host").
//
// The state belongs to the platform: every call of oauth_redirect_uri issues
// a new random state bound to the administrator's session and the plugin
// (single use, valid for 10 minutes). A plugin MUST use exactly this value as
// the OAuth "state" parameter of the sign-in it starts (the page passes it to
// the plugin's start action); the platform refuses any callback whose state it
// did not issue to this session for this plugin before the plugin is called,
// so a callback forged by another site or replayed never reaches it. The
// plugin should still match the state to the sign-in it started.
//
// # Limits
//
// A message is at most 8 MiB; a snapshot image at most 4 MiB
// (MaxSnapshotSize). A plugin only ever affects its own devices: the core
// knows the plugin from the socket it connected to.
package pluginsdk
