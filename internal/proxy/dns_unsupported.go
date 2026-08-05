//go:build !linux && !darwin && !windows

package proxy

import (
	"context"
	"errors"
)

type platformState struct {
	Captured bool `json:"captured"`
}

func (state platformState) isZero() bool { return !state.Captured }

func (state platformState) validate() error {
	if !state.Captured {
		return errors.New("captured DNS state is empty")
	}
	return nil
}

func capturePlatformState(context.Context, *Manager) (platformState, error) {
	return platformState{}, errors.New("system DNS redirection is unsupported on this operating system")
}

func redirectPlatform(context.Context, *Manager) error {
	return errors.New("system DNS redirection is unsupported on this operating system")
}

func restorePlatform(context.Context, *Manager, platformState) error {
	return errors.New("system DNS redirection is unsupported on this operating system")
}
