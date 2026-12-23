package mettr

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const relayed = "104.16.0.1"

func headers(pairs ...string) http.Header {
	header := http.Header{}
	for i := 0; i < len(pairs); i += 2 {
		header.Set(pairs[i], pairs[i+1])
	}
	return header
}

func handed(place string) http.Header {
	return headers(PlaceHeader, url.PathEscape(place), "CF-IPCountry", "DE")
}

func TestThePlaceInCloudflaresHeaders(t *testing.T) {
	env(t)
	equal(t, Place{
		Country: "PL", Region: "Lesser Poland", RegionCode: "12", City: "Kraków", Lat: number("50.06"), Lon: number("19.94"), Timezone: "Europe/Warsaw",
	}, VisitorPlace(relayed, headers(
		"CF-IPCountry", "PL", "CF-Region", "Lesser Poland", "CF-Region-Code", "12", "CF-IPCity", "Kraków",
		"CF-IPLatitude", "50.06", "CF-IPLongitude", "19.94", "CF-Timezone", "Europe/Warsaw",
	)))
}

func TestAPlaceLeavesOutWhatMettrWouldRefuse(t *testing.T) {
	env(t)
	equal(t, Place{Country: "UA", Region: strings.Repeat("é", 100)}, VisitorPlace(relayed, headers(
		"CF-IPCountry", "UA", "CF-Region", strings.Repeat("é", 101), "CF-IPCity", "\xc3", "CF-IPLatitude", "91", "CF-IPLongitude", "NaN", "CF-Timezone", "a b",
	)))
}

func TestNoPlaceWithoutACountryOrAwayFromCloudflare(t *testing.T) {
	env(t)
	for _, header := range []http.Header{headers(), headers("CF-IPCountry", "XX"), headers("CF-IPCountry", "T1")} {
		if place := VisitorPlace(relayed, header); place != nil {
			t.Errorf("%v gave %v", header, place)
		}
	}
	if place := VisitorPlace("203.0.113.7", headers("CF-IPCountry", "UA")); place != nil {
		t.Errorf("away from Cloudflare: %v", place)
	}
}

func TestTheRelayMayBeTheVisitorsAddressAlready(t *testing.T) {
	env(t)
	for _, pair := range [][2]string{{"::ffff:203.0.113.9", "203.0.113.9"}, {"2001:db8::7", "2001:DB8:0::7"}} {
		equal(t, Place{Country: "UA"}, VisitorPlace(pair[0], headers("CF-IPCountry", "UA", "CF-Connecting-IP", pair[1])))
	}
	for _, pair := range [][2]string{{"198.51.100.4", "203.0.113.9"}, {"nonsense", "nonsense"}} {
		if place := VisitorPlace(pair[0], headers("CF-IPCountry", "UA", "CF-Connecting-IP", pair[1])); place != nil {
			t.Errorf("%v gave %v", pair, place)
		}
	}
}

func TestTheWorkersPlaceOnceItIsOn(t *testing.T) {
	env(t)
	const kyiv = `{"country":"UA","city":"Kyiv"}`
	germany := map[string]any{"country": "DE"}
	t.Setenv("METTR_WORKER", "")
	equal(t, germany, VisitorPlace(relayed, handed(kyiv)))

	t.Setenv("METTR_WORKER", "true")
	equal(t, Place{Country: "UA", City: "Kyiv"}, VisitorPlace(relayed, handed(kyiv)))
	equal(t, germany, VisitorPlace(relayed, handed("nonsense")))
	equal(t, germany, VisitorPlace(relayed, headers("CF-IPCountry", "DE")))
}

func TestAnEventCarriesItsVisitorsPlace(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = relayed + ":1"
	r.Header.Set("CF-IPCountry", "UA")
	visitor := c.VisitorFromRequest(r)

	c.Record(Event{Type: "event", Name: "signup"}, visitor)
	c.Record(Event{Type: "event", Name: "other", IP: "198.51.100.1"}, visitor)
	c.Flush()

	sent := f.events()
	equal(t, map[string]any{"country": "UA"}, sent[0]["place"])
	if _, ok := sent[1]["place"]; ok {
		t.Error("a place beside another address")
	}
}
