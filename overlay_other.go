//go:build !windows

package main

// Окошко поверх игры есть только в Windows.
func startOverlay(*App, func()) overlayer { return nil }
