package store

const (
	PrefixServices   = "/services/"
	PrefixRoutes     = "/routes/"
	PrefixCertificates = "/certificates/"
	PrefixConfigurations = "/configs/"
	PrefixSecrets    = "/secrets/"
	PrefixNamespaces = "/namespaces/"
)

func ServiceKey(namespace, name string) string {
	return PrefixServices + namespace + "/" + name
}

func RouteKey(namespace, name string) string {
	return PrefixRoutes + namespace + "/" + name
}

func CertificateKey(namespace, name string) string {
	return PrefixCertificates + namespace + "/" + name
}

func ConfigurationKey(namespace, name string) string {
	return PrefixConfigurations + namespace + "/" + name
}

func SecretKey(namespace, name string) string {
	return PrefixSecrets + namespace + "/" + name
}

func NamespaceKey(namespace string) string {
	return PrefixNamespaces + namespace
}

func ServicePrefix(namespace string) string {
	if namespace == "" {
		return PrefixServices
	}
	return PrefixServices + namespace + "/"
}

func RoutePrefix(namespace string) string {
	if namespace == "" {
		return PrefixRoutes
	}
	return PrefixRoutes + namespace + "/"
}

func CertificatePrefix(namespace string) string {
	if namespace == "" {
		return PrefixCertificates
	}
	return PrefixCertificates + namespace + "/"
}

func ConfigurationPrefix(namespace string) string {
	if namespace == "" {
		return PrefixConfigurations
	}
	return PrefixConfigurations + namespace + "/"
}

func SecretPrefix(namespace string) string {
	if namespace == "" {
		return PrefixSecrets
	}
	return PrefixSecrets + namespace + "/"
}
