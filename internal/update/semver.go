package update

import (
	"fmt"
	"strconv"
	"strings"
)

// parseVersion は "X.Y.Z" (先頭の v は省略可) を数値に分ける。
func parseVersion(s string) ([3]int, error) {
	var v [3]int
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) != 3 {
		return v, fmt.Errorf("版番号の形式が不正です: %q (X.Y.Z の形)", s)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, fmt.Errorf("版番号の形式が不正です: %q (X.Y.Z の形)", s)
		}
		v[i] = n
	}
	return v, nil
}

// isNewer は latest が current より新しいかを返す。
func isNewer(latest, current string) (bool, error) {
	l, err := parseVersion(latest)
	if err != nil {
		return false, fmt.Errorf("最新版の%w", err)
	}
	c, err := parseVersion(current)
	if err != nil {
		return false, fmt.Errorf("今の版の%w", err)
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i], nil
		}
	}
	return false, nil
}
