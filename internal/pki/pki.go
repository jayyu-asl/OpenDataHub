package pki

import "time"

const (
	LeafLifetime  = 30 * 24 * time.Hour
	WarningWindow = 7 * 24 * time.Hour

	StateOK         = "ok"
	StateRenewalDue = "renewal_due"
	StateWarning    = "warning"
	StateExpired    = "expired"

	renewalNumerator   = 2
	renewalDenominator = 3
)

func RenewalDueAt(notBefore, notAfter time.Time) time.Time {
	return notBefore.Add(lifetime(notBefore, notAfter) * renewalNumerator / renewalDenominator)
}

func WarningAt(notAfter time.Time) time.Time {
	return notAfter.Add(-WarningWindow)
}

func RenewalDue(now, notBefore, notAfter time.Time) bool {
	return !now.Before(RenewalDueAt(notBefore, notAfter))
}

func State(now, notBefore, notAfter time.Time) string {
	switch {
	case !now.Before(notAfter):
		return StateExpired
	case !now.Before(WarningAt(notAfter)):
		return StateWarning
	case !now.Before(RenewalDueAt(notBefore, notAfter)):
		return StateRenewalDue
	}
	return StateOK
}

func lifetime(notBefore, notAfter time.Time) time.Duration {
	if !notAfter.After(notBefore) {
		return 0
	}
	return notAfter.Sub(notBefore)
}
