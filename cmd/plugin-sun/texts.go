package main

import "smarthome/internal/solar"

// langTexts are the display texts of one language.
type langTexts struct {
	deviceName string
	noLocation string // reason while the home has no location
	noNext     string // reason when no sunrise/sunset is in sight
	names      map[string]string
	phases     map[string]string

	polarDay, polarNight             string // reasons for sunrise/sunset
	neverDeepEnough, neverHighEnough string // reasons for twilight times
}

var textsDE = langTexts{
	deviceName: "Sonne",
	noLocation: "Standort fehlt – bitte unter Einstellungen den Standort des Zuhauses festlegen",
	noNext:     "In den nächsten 12 Monaten kein Ereignis (Polartag oder Polarnacht)",
	names: map[string]string{
		capAbove: "Sonne über dem Horizont", capElev: "Elevation", capAzimuth: "Azimut", capPhase: "Phase",
		"dawn_astronomical": "Morgendämmerung astronomisch", "dawn_nautical": "Morgendämmerung nautisch",
		"dawn_civil": "Morgendämmerung bürgerlich", "sunrise": "Sonnenaufgang", "solar_noon": "Sonnenmittag",
		"sunset": "Sonnenuntergang", "dusk_civil": "Abenddämmerung bürgerlich",
		"dusk_nautical": "Abenddämmerung nautisch", "dusk_astronomical": "Abenddämmerung astronomisch",
		capNextRise: "Nächster Sonnenaufgang", capNextSet: "Nächster Sonnenuntergang", capLength: "Tageslänge",
		capEvent: "Sonnenereignis",
	},
	phases: map[string]string{phaseNight: "Nacht", phaseAstronomical: "Astronomische Dämmerung",
		phaseNautical: "Nautische Dämmerung", phaseCivil: "Bürgerliche Dämmerung", phaseDay: "Tag"},
	polarDay:        "Polartag: die Sonne geht heute nicht unter",
	polarNight:      "Polarnacht: die Sonne geht heute nicht auf",
	neverDeepEnough: "Tritt heute nicht auf: die Sonne sinkt nicht tief genug",
	neverHighEnough: "Tritt heute nicht auf: die Sonne steigt nicht hoch genug",
}

var textsEN = langTexts{
	deviceName: "Sun",
	noLocation: "Location missing – please set the home's location under Settings",
	noNext:     "No event within the next 12 months (polar day or night)",
	names: map[string]string{
		capAbove: "Sun above the horizon", capElev: "Elevation", capAzimuth: "Azimuth", capPhase: "Phase",
		"dawn_astronomical": "Astronomical dawn", "dawn_nautical": "Nautical dawn",
		"dawn_civil": "Civil dawn", "sunrise": "Sunrise", "solar_noon": "Solar noon",
		"sunset": "Sunset", "dusk_civil": "Civil dusk",
		"dusk_nautical": "Nautical dusk", "dusk_astronomical": "Astronomical dusk",
		capNextRise: "Next sunrise", capNextSet: "Next sunset", capLength: "Day length",
		capEvent: "Sun event",
	},
	phases: map[string]string{phaseNight: "Night", phaseAstronomical: "Astronomical twilight",
		phaseNautical: "Nautical twilight", phaseCivil: "Civil twilight", phaseDay: "Day"},
	polarDay:        "Polar day: the sun does not set today",
	polarNight:      "Polar night: the sun does not rise today",
	neverDeepEnough: "Does not occur today: the sun does not sink low enough",
	neverHighEnough: "Does not occur today: the sun does not rise high enough",
}

// texts returns the texts of the system language (German unless "en").
func texts(locale string) langTexts {
	if locale == "en" {
		return textsEN
	}
	return textsDE
}

func (t langTexts) name(id string) string { return t.names[id] }

func (t langTexts) phaseLabels() map[string]string { return t.phases }

// missing is the reason a time of the day does not occur: noonElev, the
// elevation of the sun at solar noon, tells whether the sun stays above or
// below the event's elevation all day.
func (t langTexts) missing(s timeSpec, noonElev float64) string {
	switch s.zenith {
	case solar.ZenithSunrise:
		if noonElev > solar.HorizonElevation {
			return t.polarDay
		}
		return t.polarNight
	}
	if noonElev > 90-s.zenith {
		return t.neverDeepEnough
	}
	return t.neverHighEnough
}
