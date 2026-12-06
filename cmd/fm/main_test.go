package main

import "testing"

func TestParseSSHPath(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantHost  string
		wantPath  string
		wantIsSSH bool
	}{
		{
			name:      "simple SSH path",
			input:     "monster:/root",
			wantHost:  "monster",
			wantPath:  "/root",
			wantIsSSH: true,
		},
		{
			name:      "SSH path with subdirectory",
			input:     "server.example.com:/home/user/docs",
			wantHost:  "server.example.com",
			wantPath:  "/home/user/docs",
			wantIsSSH: true,
		},
		{
			name:      "SSH path with IP address",
			input:     "192.168.1.1:/var/log",
			wantHost:  "192.168.1.1",
			wantPath:  "/var/log",
			wantIsSSH: true,
		},
		{
			name:      "SSH path root",
			input:     "monster:/",
			wantHost:  "monster",
			wantPath:  "/",
			wantIsSSH: true,
		},
		{
			name:      "local relative path",
			input:     "./src",
			wantIsSSH: false,
		},
		{
			name:      "local absolute path",
			input:     "/home/user",
			wantIsSSH: false,
		},
		{
			name:      "tilde path",
			input:     "~",
			wantIsSSH: false,
		},
		{
			name:      "tilde with path",
			input:     "~/docs",
			wantIsSSH: false,
		},
		{
			name:      "Windows drive letter upper",
			input:     "C:/Users",
			wantIsSSH: false,
		},
		{
			name:      "Windows drive letter lower",
			input:     "c:/Users",
			wantIsSSH: false,
		},
		{
			name:      "no colon",
			input:     "somepath",
			wantIsSSH: false,
		},
		{
			name:      "colon but no slash after",
			input:     "host:reldir",
			wantIsSSH: false,
		},
		{
			name:      "empty host",
			input:     ":/root",
			wantIsSSH: false,
		},
		{
			name:      "host with slash (local path)",
			input:     "/etc:/root",
			wantIsSSH: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, path, isSSH := parseSSHPath(tt.input)
			if isSSH != tt.wantIsSSH {
				t.Errorf("parseSSHPath(%q) isSSH = %v, want %v", tt.input, isSSH, tt.wantIsSSH)
			}
			if isSSH {
				if host != tt.wantHost {
					t.Errorf("parseSSHPath(%q) host = %q, want %q", tt.input, host, tt.wantHost)
				}
				if path != tt.wantPath {
					t.Errorf("parseSSHPath(%q) path = %q, want %q", tt.input, path, tt.wantPath)
				}
			}
		})
	}
}
