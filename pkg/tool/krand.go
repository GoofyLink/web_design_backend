package tool

import (
	"math/rand"
	"time"
)

const (
	KC_RAND_KIND_NUM   = 0 // 纯数字
	KC_RAND_KIND_LOWER = 1 // 小写字母
	KC_RAND_KIND_UPPER = 2 // 大写字母
	KC_RAND_KIND_ALL   = 3 // 数字、大小写字母
)

// Krand generates a random string of the specified length and character kind.
func Krand(size int, kind int) string {
	ikind := kind
	kinds := [][]int{{10, 48}, {26, 97}, {26, 65}}
	result := make([]byte, size)
	isAll := kind > 2 || kind < 0

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	for i := 0; i < size; i++ {
		if isAll {
			ikind = rng.Intn(3)
		}
		scope, base := kinds[ikind][0], kinds[ikind][1]
		result[i] = uint8(base + rng.Intn(scope))
	}
	return string(result)
}
