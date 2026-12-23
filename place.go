package mettr

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"unicode/utf8"
)

// Place is where a visitor is, when known better than by the address, as
// behind Cloudflare. Country (two capital letters) is required.
type Place struct {
	Country    string   `json:"country"`
	Region     string   `json:"region,omitempty"`
	RegionCode string   `json:"region_code,omitempty"`
	City       string   `json:"city,omitempty"`
	Lat        *float64 `json:"lat,omitempty"`
	Lon        *float64 `json:"lon,omitempty"`
	Timezone   string   `json:"timezone,omitempty"`
}

var (
	country  = regexp.MustCompile(`^[A-Z]{2}$`)
	timezone = regexp.MustCompile(`^[A-Za-z0-9_+\-/]{1,64}$`)
)

// VisitorPlace is where Cloudflare says the visitor is, or nil when it says
// nothing (or did not relay the request) and mettr goes by the address.
//
// With METTR_WORKER=true a Cloudflare Worker in front of the app hands the
// place on in Mettr-Place (withPlace of @mettr/cloudflare). Otherwise it is
// in Cloudflare's own headers: the country, and the rest when the zone adds
// visitor location headers.
func VisitorPlace(relay string, header http.Header) *Place {
	if !placedByCloudflare(relay, header.Get("CF-Connecting-IP")) {
		return nil
	}
	if worker, _ := flag(os.Getenv("METTR_WORKER")); worker {
		if place := workerPlace(header.Get(PlaceHeader)); place != nil {
			return place
		}
	}
	return known(Place{
		Country:    header.Get("CF-IPCountry"),
		Region:     header.Get("CF-Region"),
		RegionCode: header.Get("CF-Region-Code"),
		City:       header.Get("CF-IPCity"),
		Lat:        number(header.Get("CF-IPLatitude")),
		Lon:        number(header.Get("CF-IPLongitude")),
		Timezone:   header.Get("CF-Timezone"),
	})
}

func workerPlace(header string) *Place {
	var place Place
	raw, err := url.PathUnescape(header)
	if err != nil || json.Unmarshal([]byte(raw), &place) != nil {
		return nil
	}
	return known(place)
}

// known keeps what mettr takes: it refuses a batch with a field it cannot
// read, so anything odd is left out. "XX" is a country Cloudflare does not
// know, "T1" is Tor.
func known(place Place) *Place {
	if !country.MatchString(place.Country) || place.Country == "XX" {
		return nil
	}
	place.Region = short(place.Region, 100)
	place.RegionCode = short(place.RegionCode, 10)
	place.City = short(place.City, 100)
	place.Lat = within(place.Lat, 90)
	place.Lon = within(place.Lon, 180)
	if !timezone.MatchString(place.Timezone) {
		place.Timezone = ""
	}
	return &place
}

func short(text string, length int) string {
	if !utf8.ValidString(text) {
		return ""
	}
	if runes := []rune(text); len(runes) > length {
		return string(runes[:length])
	}
	return text
}

func number(text string) *float64 {
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil
	}
	return &value
}

// within also drops NaN, which JSON cannot carry.
func within(value *float64, most float64) *float64 {
	if value == nil || !(*value >= -most && *value <= most) {
		return nil
	}
	return value
}
