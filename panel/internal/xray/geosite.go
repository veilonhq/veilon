package xray

import (
	"errors"
	"os"
	"strings"
	"sync"
	"time"
)

// AdultGeosite is the geosite category blocked by the adult content filter.
const AdultGeosite = "geosite:category-porn"

// GeoDomain is one entry of a geosite category.
type GeoDomain struct {
	// Type: "keyword" (plain), "regexp", "domain" (the name and its
	// subdomains) or "full".
	Type  string
	Value string
}

type geoKey struct {
	path string
	size int64
	mod  time.Time
	cat  string
}

var (
	geoMu    sync.Mutex
	geoCache = map[geoKey][]GeoDomain{}
)

// GeositeCategory reads one category (such as "category-porn") from a
// geosite.dat file. It returns nil without error when the file has no
// such category, and caches the result until the file changes (a geo
// update replaces it).
func GeositeCategory(path, category string) ([]GeoDomain, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	k := geoKey{path, st.Size(), st.ModTime(), strings.ToUpper(category)}
	geoMu.Lock()
	if v, ok := geoCache[k]; ok {
		geoMu.Unlock()
		return v, nil
	}
	geoMu.Unlock()
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	v, err := parseGeositeCategory(b, k.cat)
	if err != nil {
		return nil, err
	}
	geoMu.Lock()
	for old := range geoCache {
		if old.path == path && old.cat == k.cat {
			delete(geoCache, old)
		}
	}
	geoCache[k] = v
	geoMu.Unlock()
	return v, nil
}

// HasGeositeCategory reports whether geosite.dat has a non-empty category.
func HasGeositeCategory(path, category string) bool {
	v, err := GeositeCategory(path, category)
	return err == nil && len(v) > 0
}

var errGeoCorrupt = errors.New("geosite.dat: malformed")

// protobuf wire reading (GeoSiteList { repeated GeoSite entry = 1; }
// GeoSite { string country_code = 1; repeated Domain domain = 2; }
// Domain { Type type = 1; string value = 2; }), enough for this file.
func pbVarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i] < 0x80 {
			return v, i + 1
		}
	}
	return 0, 0
}

// pbFields walks a message, calling fn for each field (bytes for
// length-delimited ones, the value for varints).
func pbFields(b []byte, fn func(field int, wire int, v uint64, data []byte) bool) error {
	for len(b) > 0 {
		tag, n := pbVarint(b)
		if n == 0 {
			return errGeoCorrupt
		}
		b = b[n:]
		field, wire := int(tag>>3), int(tag&7)
		switch wire {
		case 0:
			v, n := pbVarint(b)
			if n == 0 {
				return errGeoCorrupt
			}
			b = b[n:]
			if !fn(field, wire, v, nil) {
				return nil
			}
		case 2:
			l, n := pbVarint(b)
			if n == 0 || uint64(len(b)-n) < l {
				return errGeoCorrupt
			}
			data := b[n : n+int(l)]
			b = b[n+int(l):]
			if !fn(field, wire, 0, data) {
				return nil
			}
		case 1:
			if len(b) < 8 {
				return errGeoCorrupt
			}
			b = b[8:]
		case 5:
			if len(b) < 4 {
				return errGeoCorrupt
			}
			b = b[4:]
		default:
			return errGeoCorrupt
		}
	}
	return nil
}

var geoTypes = map[uint64]string{0: "keyword", 1: "regexp", 2: "domain", 3: "full"}

func parseGeositeCategory(b []byte, cat string) ([]GeoDomain, error) {
	var out []GeoDomain
	var perr error
	err := pbFields(b, func(field, wire int, _ uint64, site []byte) bool {
		if field != 1 || wire != 2 {
			return true
		}
		var code string
		var domains [][]byte
		if e := pbFields(site, func(f, w int, _ uint64, d []byte) bool {
			switch {
			case f == 1 && w == 2:
				code = string(d)
				if !strings.EqualFold(code, cat) {
					return false // not this category: skip the rest
				}
			case f == 2 && w == 2:
				domains = append(domains, d)
			}
			return true
		}); e != nil {
			perr = e
			return false
		}
		if !strings.EqualFold(code, cat) {
			return true
		}
		for _, d := range domains {
			var g GeoDomain
			typ := uint64(0)
			if e := pbFields(d, func(f, w int, v uint64, data []byte) bool {
				switch {
				case f == 1 && w == 0:
					typ = v
				case f == 2 && w == 2:
					g.Value = string(data)
				}
				return true
			}); e != nil {
				perr = e
				return false
			}
			if t, ok := geoTypes[typ]; ok && g.Value != "" {
				g.Type = t
				out = append(out, g)
			}
		}
		return false // found
	})
	if err == nil {
		err = perr
	}
	return out, err
}
