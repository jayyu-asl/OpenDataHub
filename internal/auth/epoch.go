package auth

import "github.com/jayyu-asl/OpenDataHub/internal/api"

const reasonEpochNotHeld = "epoch_not_held"

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

func (s *Service) holdsEpoch() bool {
	return s.epoch != nil && s.epoch.Holds()
}

func (s *Service) controllerEpoch() int64 {
	if s.epoch == nil {
		return 0
	}
	return s.epoch.Value()
}

func epochDenial() error {
	return api.Deny(api.CodeForbidden, map[string]string{"reason": reasonEpochNotHeld})
}
