package main

import "testing"

func TestKind(t *testing.T) {
	for text, want := range map[string]string{
		"Permission is hereby granted, free of charge,\n to any person obtaining a copy": "MIT",
		"Apache License\n   Version 2.0, January 2004":                                   "Apache-2.0",
		"GNU LESSER GENERAL PUBLIC LICENSE":                                              "",
		"All rights reserved.":                                                           "",
	} {
		if got := kind(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}
