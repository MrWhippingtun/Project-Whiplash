//go:build !windows

package main

import "context"

func (a *app) relayPad(context.Context, string, int) {}
