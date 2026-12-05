//go:build !unix

package main

func checkStateDir(string) error { return nil }
