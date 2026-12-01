package tool

import "github.com/shopspring/decimal"

var oneHundredDecimal = decimal.NewFromInt(100)

// Fen2Yuan converts fen (cents) to yuan truncated to 2 decimal places.
func Fen2Yuan(fen int64) float64 {
	y, _ := decimal.NewFromInt(fen).Div(oneHundredDecimal).Truncate(2).Float64()
	return y
}

// Yuan2Fen converts yuan to fen (cents) truncated to an integer.
func Yuan2Fen(yuan float64) int64 {
	f, _ := decimal.NewFromFloat(yuan).Mul(oneHundredDecimal).Truncate(0).Float64()
	return int64(f)
}
