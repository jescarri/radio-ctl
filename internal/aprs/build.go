package aprs

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// ToCall is radio-ctl's destination (product identifier) for packets it
// originates. APZxxx is the experimental block of the APRS device-ID list.
const ToCall = "APZRCT"

// MaxMessageText is the longest message text (APRS 1.0.1: 67 characters).
const MaxMessageText = 67

// MessageInfo builds ":ADDRESSEE:text{id".
func MessageInfo(addressee, text, id string) (string, error) {
	addressee = strings.ToUpper(strings.TrimSpace(addressee))
	if addressee == "" || len(addressee) > 9 {
		return "", errors.New("aprs: addressee must be 1–9 characters")
	}
	if len(text) > MaxMessageText {
		return "", fmt.Errorf("aprs: message longer than %d characters", MaxMessageText)
	}
	if strings.ContainsAny(text, "|~{") {
		return "", errors.New("aprs: message text may not contain | ~ {")
	}
	if len(id) > 5 {
		return "", errors.New("aprs: message id longer than 5 characters")
	}
	s := fmt.Sprintf(":%-9s:%s", addressee, text)
	if id != "" {
		s += "{" + id
	}
	return s, nil
}

// AckInfo builds the acknowledgement of message id from addressee.
func AckInfo(addressee, id string) string { return fmt.Sprintf(":%-9s:ack%s", addressee, id) }

// RejInfo builds a reject.
func RejInfo(addressee, id string) string { return fmt.Sprintf(":%-9s:rej%s", addressee, id) }

// PositionInfo builds an uncompressed position without timestamp
// ("=" when messaging capable), e.g. "=4916.00N/12300.00W-comment".
func PositionInfo(lat, lon float64, table, code byte, messaging bool, comment string) (string, error) {
	if math.IsNaN(lat) || math.IsNaN(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return "", errors.New("aprs: position out of range")
	}
	ns, ew := 'N', 'E'
	if lat < 0 {
		ns, lat = 'S', -lat
	}
	if lon < 0 {
		ew, lon = 'W', -lon
	}
	latD := math.Floor(lat)
	latM := (lat - latD) * 60
	lonD := math.Floor(lon)
	lonM := (lon - lonD) * 60
	// Round minutes to hundredths without producing 60.00.
	latM = math.Min(math.Round(latM*100)/100, 59.99)
	lonM = math.Min(math.Round(lonM*100)/100, 59.99)
	dti := '!'
	if messaging {
		dti = '='
	}
	return fmt.Sprintf("%c%02.0f%05.2f%c%c%03.0f%05.2f%c%c%s", dti, latD, latM, ns, table, lonD, lonM, ew, code, comment), nil
}
