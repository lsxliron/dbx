package backend

import "testing"

func TestSecretURLOption(t *testing.T) {
	for _, tt := range []struct {
		name, value string
		want        bool
	}{
		{"tlsCertificateKeyFilePassword", "x", true},
		{"TLSCERTIFICATEKEYFILEPASSWORD", "", true},
		{"sslPEMKeyPassword", "x", true},
		{"proxyPassword", "x", true},
		{"proxyUsername", "x", false},
		{"authMechanismProperties", "AWS_SESSION_TOKEN:x", true},
		{"authMechanismProperties", "SERVICE_NAME:mongo,aws_session_token:x", true},
		{"authMechanismProperties", "SERVICE_NAME:mongodb", false},
		{"tlsCertificateKeyFile", "/k.pem", false},
		{"authSource", "admin", false},
	} {
		if got := SecretURLOption(tt.name, tt.value); got != tt.want {
			t.Errorf("SecretURLOption(%q, %q) = %v", tt.name, tt.value, got)
		}
	}
}
