//go:build !linux

package main

import (
	"context"
	"errors"
	"os"
)

var errPrivatePlatform = errors.New("the private runtime requires Linux with Bubblewrap")

func checkPrivateRuntime(context.Context, privateProfile) error { return errPrivatePlatform }

func privateRuntimeMain([]string) int { return 1 }

func startPrivateRuntime(context.Context, privateProfile, disclosureCheck, string) (*privateConversation, error) {
	return nil, errPrivatePlatform
}

func acquirePrivacyGuard(string) (*os.File, error) { return nil, errPrivatePlatform }
func setPrivacyLock(string) error                  { return errPrivatePlatform }
func clearPrivacyLock(string) error                { return errPrivatePlatform }
