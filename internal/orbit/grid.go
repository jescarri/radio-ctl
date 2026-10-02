package orbit

import (
	"fmt"
	"strings"
)

// Grid returns the 6-character Maidenhead locator of a position (e.g. EK09kk).
func Grid(lat, lon float64) string {
	lon = min(max(lon+180, 0), 359.9999999)
	lat = min(max(lat+90, 0), 179.9999999)
	b := []byte{
		byte('A' + int(lon/20)), byte('A' + int(lat/10)),
		byte('0' + int(lon/2)%10), byte('0' + int(lat)%10),
		byte('a' + int((lon-2*float64(int(lon/2)))*12)),
		byte('a' + int((lat-float64(int(lat)))*24)),
	}
	return string(b)
}

// ParseGrid returns the centre of a 4-, 6- or 8-character Maidenhead locator.
func ParseGrid(loc string) (lat, lon float64, err error) {
	loc = strings.TrimSpace(loc)
	if n := len(loc); n != 4 && n != 6 && n != 8 {
		return 0, 0, fmt.Errorf("grid locator must have 4, 6 or 8 characters (e.g. EK09 or EK09kk)")
	}
	up := strings.ToUpper(loc)
	bad := fmt.Errorf("%q is not a Maidenhead grid locator", loc)
	if up[0] < 'A' || up[0] > 'R' || up[1] < 'A' || up[1] > 'R' || up[2] < '0' || up[2] > '9' || up[3] < '0' || up[3] > '9' {
		return 0, 0, bad
	}
	lon = float64(up[0]-'A')*20 + float64(up[2]-'0')*2
	lat = float64(up[1]-'A')*10 + float64(up[3]-'0')
	lonCell, latCell := 2.0, 1.0
	if len(up) >= 6 {
		if up[4] < 'A' || up[4] > 'X' || up[5] < 'A' || up[5] > 'X' {
			return 0, 0, bad
		}
		lonCell, latCell = 2.0/24, 1.0/24
		lon += float64(up[4]-'A') * lonCell
		lat += float64(up[5]-'A') * latCell
	}
	if len(up) == 8 {
		if up[6] < '0' || up[6] > '9' || up[7] < '0' || up[7] > '9' {
			return 0, 0, bad
		}
		lonCell, latCell = lonCell/10, latCell/10
		lon += float64(up[6]-'0') * lonCell
		lat += float64(up[7]-'0') * latCell
	}
	return lat + latCell/2 - 90, lon + lonCell/2 - 180, nil
}
