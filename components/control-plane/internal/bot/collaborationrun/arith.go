package collaborationrun

// checkedAdd adds two non-negative amounts and reports ErrOverflow instead of
// wrapping. Negative inputs are invalid: amounts are never signed deltas.
func checkedAdd(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, ErrInvalid
	}
	if a > MaxAmount*1024 || b > MaxAmount*1024 {
		return 0, ErrOverflow
	}
	sum := a + b
	if sum < a {
		return 0, ErrOverflow
	}
	return sum, nil
}

// checkedMul multiplies two non-negative amounts without wrapping.
func checkedMul(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, ErrInvalid
	}
	if a == 0 || b == 0 {
		return 0, nil
	}
	if a > (1<<63-1)/b {
		return 0, ErrOverflow
	}
	return a * b, nil
}

// fits reports whether used+extra stays within limit using a subtraction form
// that cannot overflow. used may already exceed limit (blocked roots).
func fits(used, extra, limit int64) bool {
	if used < 0 || extra < 0 || limit < 0 || used > limit {
		return false
	}
	return extra <= limit-used
}

// settlement computes the amount actually charged for one dimension and the
// overage beyond the reservation. An unknown or unusable report is charged at
// the full reservation (conservative), never at zero.
func settlement(reserved int64, known bool, reported int64) (charged, overage int64) {
	if !known || reported < 0 {
		return reserved, 0
	}
	if reported > reserved {
		return reported, reported - reserved
	}
	return reported, 0
}

// Usage anomaly markers stored with the delegation. The review markers block
// further admission until the raw report has been reconciled.
const (
	anomalyUnknown        = "usage_unknown"
	anomalyOverage        = "overage"
	anomalyOutOfRange     = "usage_out_of_range"
	anomalyCurrencyMiss   = "currency_missing"
	anomalyCurrencyChange = "currency_mismatch"
)

type usageAssessment struct {
	tokensCharged int64
	tokensOver    int64
	costCharged   int64
	costOver      int64
	known         bool
	anomaly       string
	// review is true when the report cannot be compared with the reservation
	// (different or missing currency, out-of-range numbers): the charge falls
	// back to the full reservation, the raw report is kept, and the root stops
	// admitting until the report is reconciled.
	review bool
}

func amountInRange(v int64) bool { return v >= 0 && v <= MaxAmount }

// assessUsage never discards information: an unusable dimension is charged at
// its full reservation and flagged; a usable one is charged exactly, with any
// excess over the reservation reported as overage.
func assessUsage(u Usage, reservedTokens, reservedCost int64, rootCurrency string) usageAssessment {
	a := usageAssessment{tokensCharged: reservedTokens, costCharged: reservedCost}
	tokensUsable := u.TokensKnown && amountInRange(u.Tokens)
	costUsable := u.CostKnown && amountInRange(u.CostMicros) && u.Currency == rootCurrency
	switch {
	case u.TokensKnown && !tokensUsable:
		a.anomaly, a.review = anomalyOutOfRange, true
	case u.CostKnown && !amountInRange(u.CostMicros):
		a.anomaly, a.review = anomalyOutOfRange, true
	case u.CostKnown && u.Currency == "":
		a.anomaly, a.review = anomalyCurrencyMiss, true
	case u.CostKnown && u.Currency != rootCurrency:
		a.anomaly, a.review = anomalyCurrencyChange, true
	}
	if tokensUsable {
		a.tokensCharged, a.tokensOver = settlement(reservedTokens, true, u.Tokens)
	}
	if costUsable {
		a.costCharged, a.costOver = settlement(reservedCost, true, u.CostMicros)
	}
	a.known = tokensUsable && costUsable
	if a.anomaly == "" && (a.tokensOver > 0 || a.costOver > 0) {
		a.anomaly = anomalyOverage
	}
	if a.anomaly == "" && !a.known {
		a.anomaly = anomalyUnknown
	}
	return a
}
