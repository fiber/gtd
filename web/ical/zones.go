package ical

import (
	"strconv"
	"strings"
	"time"
)

// Zone turns wall-clock times into moments: a zone of the time zone
// database, or one described by a feed's own VTIMEZONE block.
type Zone struct {
	loc    *time.Location
	custom *vtimezone
}

var zoneUTC = &Zone{loc: time.UTC}

func (z *Zone) instant(wall time.Time) time.Time {
	loc := z.loc
	if loc == nil {
		loc = z.custom.at(wall)
	}
	return time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, loc)
}

// lookupZone resolves a TZID: a name of the time zone database, a Windows
// zone name as Office 365 writes them, or a zone the feed describes itself.
// nil means: not known.
func lookupZone(id string, feed map[string]*Zone) *Zone {
	id = strings.TrimSpace(id)
	if id == "" || strings.EqualFold(id, "local") {
		return nil
	}
	if strings.EqualFold(id, "UTC") || strings.EqualFold(id, "GMT") || strings.EqualFold(id, "Z") {
		return zoneUTC
	}
	if loc, err := time.LoadLocation(id); err == nil {
		return &Zone{loc: loc}
	}
	if name, ok := windowsZones[strings.ToLower(id)]; ok {
		if loc, err := time.LoadLocation(name); err == nil {
			return &Zone{loc: loc}
		}
	}
	// Some writers put a prefix before the name: "/vendor.example/Europe/Berlin".
	if parts := strings.Split(strings.Trim(id, "/"), "/"); len(parts) > 2 {
		if loc, err := time.LoadLocation(strings.Join(parts[len(parts)-2:], "/")); err == nil {
			return &Zone{loc: loc}
		}
	}
	if z := feed[id]; z != nil {
		return z
	}
	return nil
}

// vtimezone is a zone as a feed describes it: its standard time and, if it
// has one, its summer time, each with the offset it brings and when it
// begins. It is the fallback for a zone name nobody knows.
type vtimezone struct {
	id  string
	obs []observance
}

type observance struct {
	offset    int // seconds east of UTC, from TZOFFSETTO
	start     time.Time
	rule      *rule // yearly, as a rule; nil: it began once and stays
	hasOffset bool
	hasStart  bool
}

func (o *observance) set(l line) {
	switch l.name {
	case "TZOFFSETTO":
		v := strings.TrimSpace(l.value)
		if len(v) < 5 {
			return
		}
		h, err1 := strconv.Atoi(v[1:3])
		m, err2 := strconv.Atoi(v[3:5])
		if err1 != nil || err2 != nil || (v[0] != '+' && v[0] != '-') {
			return
		}
		o.offset = h*3600 + m*60
		if v[0] == '-' {
			o.offset = -o.offset
		}
		o.hasOffset = true
	case "DTSTART":
		t, err := time.Parse("20060102T150405", strings.TrimSuffix(strings.TrimSpace(l.value), "Z"))
		o.start, o.hasStart = t, err == nil
	case "RRULE":
		if r, ok := parseRule(l.value); ok {
			o.rule = r
		}
	}
}

// at returns the offset in force at a wall-clock time: that of the
// observance that began last before it.
func (v *vtimezone) at(wall time.Time) *time.Location {
	best, bestAt := v.obs[0], time.Time{}
	found := false
	for _, o := range v.obs {
		var last time.Time
		ok := false
		if o.rule == nil {
			last, ok = o.start, !o.start.After(wall)
		} else {
			o.rule.each(o.start, nil, time.UTC, wall.AddDate(-2, 0, 0), func(t time.Time) bool {
				if t.After(wall) {
					return false
				}
				last, ok = t, true
				return true
			})
		}
		if ok && (!found || last.After(bestAt)) {
			best, bestAt, found = o, last, true
		}
	}
	return time.FixedZone(v.id, best.offset)
}

// windowsZones maps the zone names Windows and Office 365 use to names of
// the time zone database (after the CLDR "windowsZones" table, its default
// territory for each). Keys are lower case.
var windowsZones = map[string]string{
	"dateline standard time":          "Etc/GMT+12",
	"utc-11":                          "Etc/GMT+11",
	"aleutian standard time":          "America/Adak",
	"hawaiian standard time":          "Pacific/Honolulu",
	"marquesas standard time":         "Pacific/Marquesas",
	"alaskan standard time":           "America/Anchorage",
	"utc-09":                          "Etc/GMT+9",
	"pacific standard time (mexico)":  "America/Tijuana",
	"utc-08":                          "Etc/GMT+8",
	"pacific standard time":           "America/Los_Angeles",
	"us mountain standard time":       "America/Phoenix",
	"mountain standard time (mexico)": "America/Mazatlan",
	"mountain standard time":          "America/Denver",
	"yukon standard time":             "America/Whitehorse",
	"central america standard time":   "America/Guatemala",
	"central standard time":           "America/Chicago",
	"easter island standard time":     "Pacific/Easter",
	"central standard time (mexico)":  "America/Mexico_City",
	"canada central standard time":    "America/Regina",
	"sa pacific standard time":        "America/Bogota",
	"eastern standard time (mexico)":  "America/Cancun",
	"eastern standard time":           "America/New_York",
	"haiti standard time":             "America/Port-au-Prince",
	"cuba standard time":              "America/Havana",
	"us eastern standard time":        "America/Indiana/Indianapolis",
	"turks and caicos standard time":  "America/Grand_Turk",
	"paraguay standard time":          "America/Asuncion",
	"atlantic standard time":          "America/Halifax",
	"venezuela standard time":         "America/Caracas",
	"central brazilian standard time": "America/Cuiaba",
	"sa western standard time":        "America/La_Paz",
	"pacific sa standard time":        "America/Santiago",
	"newfoundland standard time":      "America/St_Johns",
	"tocantins standard time":         "America/Araguaina",
	"e. south america standard time":  "America/Sao_Paulo",
	"sa eastern standard time":        "America/Cayenne",
	"argentina standard time":         "America/Argentina/Buenos_Aires",
	"greenland standard time":         "America/Nuuk",
	"montevideo standard time":        "America/Montevideo",
	"magallanes standard time":        "America/Punta_Arenas",
	"saint pierre standard time":      "America/Miquelon",
	"bahia standard time":             "America/Bahia",
	"utc-02":                          "Etc/GMT+2",
	"mid-atlantic standard time":      "Etc/GMT+2",
	"azores standard time":            "Atlantic/Azores",
	"cape verde standard time":        "Atlantic/Cape_Verde",
	"utc":                             "Etc/UTC",
	"coordinated universal time":      "Etc/UTC",
	"gmt standard time":               "Europe/London",
	"greenwich standard time":         "Atlantic/Reykjavik",
	"sao tome standard time":          "Africa/Sao_Tome",
	"morocco standard time":           "Africa/Casablanca",
	"w. europe standard time":         "Europe/Berlin",
	"central europe standard time":    "Europe/Budapest",
	"romance standard time":           "Europe/Paris",
	"central european standard time":  "Europe/Warsaw",
	"w. central africa standard time": "Africa/Lagos",
	"jordan standard time":            "Asia/Amman",
	"gtb standard time":               "Europe/Bucharest",
	"middle east standard time":       "Asia/Beirut",
	"egypt standard time":             "Africa/Cairo",
	"e. europe standard time":         "Europe/Chisinau",
	"syria standard time":             "Asia/Damascus",
	"west bank standard time":         "Asia/Hebron",
	"south africa standard time":      "Africa/Johannesburg",
	"fle standard time":               "Europe/Kyiv",
	"israel standard time":            "Asia/Jerusalem",
	"south sudan standard time":       "Africa/Juba",
	"kaliningrad standard time":       "Europe/Kaliningrad",
	"sudan standard time":             "Africa/Khartoum",
	"libya standard time":             "Africa/Tripoli",
	"namibia standard time":           "Africa/Windhoek",
	"arabic standard time":            "Asia/Baghdad",
	"turkey standard time":            "Europe/Istanbul",
	"arab standard time":              "Asia/Riyadh",
	"belarus standard time":           "Europe/Minsk",
	"russian standard time":           "Europe/Moscow",
	"e. africa standard time":         "Africa/Nairobi",
	"volgograd standard time":         "Europe/Volgograd",
	"iran standard time":              "Asia/Tehran",
	"arabian standard time":           "Asia/Dubai",
	"astrakhan standard time":         "Europe/Astrakhan",
	"azerbaijan standard time":        "Asia/Baku",
	"russia time zone 3":              "Europe/Samara",
	"mauritius standard time":         "Indian/Mauritius",
	"saratov standard time":           "Europe/Saratov",
	"georgian standard time":          "Asia/Tbilisi",
	"caucasus standard time":          "Asia/Yerevan",
	"afghanistan standard time":       "Asia/Kabul",
	"west asia standard time":         "Asia/Tashkent",
	"ekaterinburg standard time":      "Asia/Yekaterinburg",
	"pakistan standard time":          "Asia/Karachi",
	"qyzylorda standard time":         "Asia/Qyzylorda",
	"india standard time":             "Asia/Kolkata",
	"sri lanka standard time":         "Asia/Colombo",
	"nepal standard time":             "Asia/Kathmandu",
	"central asia standard time":      "Asia/Almaty",
	"bangladesh standard time":        "Asia/Dhaka",
	"omsk standard time":              "Asia/Omsk",
	"myanmar standard time":           "Asia/Yangon",
	"se asia standard time":           "Asia/Bangkok",
	"altai standard time":             "Asia/Barnaul",
	"w. mongolia standard time":       "Asia/Hovd",
	"north asia standard time":        "Asia/Krasnoyarsk",
	"n. central asia standard time":   "Asia/Novosibirsk",
	"tomsk standard time":             "Asia/Tomsk",
	"china standard time":             "Asia/Shanghai",
	"north asia east standard time":   "Asia/Irkutsk",
	"singapore standard time":         "Asia/Singapore",
	"w. australia standard time":      "Australia/Perth",
	"taipei standard time":            "Asia/Taipei",
	"ulaanbaatar standard time":       "Asia/Ulaanbaatar",
	"aus central w. standard time":    "Australia/Eucla",
	"transbaikal standard time":       "Asia/Chita",
	"tokyo standard time":             "Asia/Tokyo",
	"north korea standard time":       "Asia/Pyongyang",
	"korea standard time":             "Asia/Seoul",
	"yakutsk standard time":           "Asia/Yakutsk",
	"cen. australia standard time":    "Australia/Adelaide",
	"aus central standard time":       "Australia/Darwin",
	"e. australia standard time":      "Australia/Brisbane",
	"aus eastern standard time":       "Australia/Sydney",
	"west pacific standard time":      "Pacific/Port_Moresby",
	"tasmania standard time":          "Australia/Hobart",
	"vladivostok standard time":       "Asia/Vladivostok",
	"lord howe standard time":         "Australia/Lord_Howe",
	"bougainville standard time":      "Pacific/Bougainville",
	"russia time zone 10":             "Asia/Srednekolymsk",
	"magadan standard time":           "Asia/Magadan",
	"norfolk standard time":           "Pacific/Norfolk",
	"sakhalin standard time":          "Asia/Sakhalin",
	"central pacific standard time":   "Pacific/Guadalcanal",
	"russia time zone 11":             "Asia/Kamchatka",
	"new zealand standard time":       "Pacific/Auckland",
	"utc+12":                          "Etc/GMT-12",
	"fiji standard time":              "Pacific/Fiji",
	"chatham islands standard time":   "Pacific/Chatham",
	"utc+13":                          "Etc/GMT-13",
	"tonga standard time":             "Pacific/Tongatapu",
	"samoa standard time":             "Pacific/Apia",
	"line islands standard time":      "Pacific/Kiritimati",
	"tzone://microsoft/utc":           "Etc/UTC",
	"central europe time":             "Europe/Berlin",
	"(utc+01:00) amsterdam, berlin, bern, rome, stockholm, vienna": "Europe/Berlin",
	"(utc) dublin, edinburgh, lisbon, london":                      "Europe/London",
	"(utc-05:00) eastern time (us & canada)":                       "America/New_York",
	"(utc-06:00) central time (us & canada)":                       "America/Chicago",
	"(utc-07:00) mountain time (us & canada)":                      "America/Denver",
	"(utc-08:00) pacific time (us & canada)":                       "America/Los_Angeles",
}
