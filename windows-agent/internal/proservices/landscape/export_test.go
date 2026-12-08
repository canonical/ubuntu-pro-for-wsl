package landscape

import (
	"context"

	"google.golang.org/grpc/credentials"
)

// WithHostname allows tests to override the hostname.
func WithHostname(hostname string) Option {
	return func(o *options) {
		o.hostname = hostname
	}
}

// WithHomeDir allows tests to override the homedir, avoiding the dependency on GetEnv('UserProfile') which prevents parallel tests.
func WithHomeDir(homeDir string) Option {
	return func(o *options) {
		o.homedir = homeDir
	}
}

// WithDownloadDir allows tests to override temporary download directories.
func WithDownloadDir(downloadDir string) Option {
	return func(o *options) {
		o.downloaddir = downloadDir
	}
}

// Connected returns true if the gRPC connection is active.
func (s *Service) Connected() bool {
	return s.connected()
}

// IsALPNRejection exposes the ALPN rejection matcher for testing.
func IsALPNRejection(err error) bool {
	return isALPNRejection(err)
}

// ALPNErrSubstring exposes the gRPC ALPN marker for testing.
const ALPNErrSubstring = alpnErrSubstring

// TransportCredentials exposes the Landscape credentials factory for testing.
func TransportCredentials(ctx context.Context, sslPublicKeyPath string, alpnDisabled bool) (credentials.TransportCredentials, error) {
	return transportCredentials(ctx, sslPublicKeyPath, alpnDisabled)
}
