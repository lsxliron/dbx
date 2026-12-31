package backend

import "strings"

// SecretURLOption reports a connection-string option whose value is a
// secret: a key file's password, a SOCKS5 proxy's password, or AWS
// credentials for MONGODB-AWS. The
// name and value are already percent-decoded. The config may not hold such
// an option, and config show hides its value.
func SecretURLOption(name, value string) bool {
	switch strings.ToLower(name) {
	case "tlscertificatekeyfilepassword", "sslpemkeypassword", "proxypassword":
		return true
	case "authmechanismproperties":
		return strings.Contains(strings.ToUpper(value), "AWS_SESSION_TOKEN")
	}
	return false
}
