package money

import (
	"errors"
	"strconv"
	"strings"
)

// Paise accepts plain decimal rupees without any floating point conversion.
func Paise(value string) (int64, error) {
	whole, fraction, _ := strings.Cut(value, ".")
	if whole == "" || whole == "-" || len(fraction) > 2 || strings.HasSuffix(value, ".") {
		return 0, errors.New("invalid decimal rupees")
	}
	for _, c := range strings.TrimPrefix(whole, "-") + fraction {
		if c < '0' || c > '9' {
			return 0, errors.New("invalid decimal rupees")
		}
	}
	return strconv.ParseInt(whole+fraction+strings.Repeat("0", 2-len(fraction)), 10, 64)
}
