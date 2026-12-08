// Package testutils implements helper functions for frequently needed functionality
// in tests.
package testutils

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/canonical/ubuntu-pro-for-wsl/common"
	"github.com/canonical/ubuntu-pro-for-wsl/wsl-pro-service/internal/system"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
	"golang.org/x/exp/slices"
)

// SystemMock is used to override system's behaviour. Its control parameters are not thread safe.
// You can modify them in test setup, but after that you risk a race.
type SystemMock struct {
	// FsRoot is the path to what will be used as root for the test filesystem
	FsRoot string

	// DistroHostname is the hostname of the distro. Make nil to cause an error.
	DistroHostname *string

	// WslDistroNameEnv is the value that the mocked Getenv(WSL_DISTRO_NAME) or wslpath -w / will display
	WslDistroName string

	// WslDistroNameEnvEnabled sets the mocked WSL_DISTRO_NAME to $WslDistroName when true, and to an empty
	// string when false
	WslDistroNameEnvEnabled bool

	// UserProfileDirEnv is the value that the mocked WSL2_USER_PROFILE environment variable will display
	UserProfileDirEnv string

	// UserProfileDirEnvEnabled sets the mocked WSL2_USER_PROFILE to $UserProfileDirEnv when true, and
	// to an empty string when false
	UserProfileDirEnvEnabled bool

	// LookupGroupError makes the LookupGroup function fail.
	LandscapeGroupGID string

	// extraEnv are extra environment variables that will be passed to mocked executables
	extraEnv []string

	// controlArgs is a hash set of knobs affecting the behaviour of mocks that might not be
	// affected by the extraEnv from above.
	controlArgs map[controlArg]struct{}
}

var (
	// defaultWindowsMount is the default path used in tests to set the windows filesystem mount.
	defaultWindowsMount = "/mnt/d/"

	// windowsUserProfileDir is the default path used in tests to store the Windows agent address file.
	windowsUserProfileDir = `D:\Users\TestUser\`
	linuxUserProfileDir   = filepath.Join(defaultWindowsMount, "Users/TestUser/")

	// defaultPublicDir is the default path used in tests to store the address of the Windows Agent service.
	defaultPublicDir = filepath.Join(linuxUserProfileDir, common.UserProfileDir)

	//go:embed filesystem_defaults/os-release
	defaultOsReleaseContents []byte

	//go:embed filesystem_defaults/proc.mounts
	defaultProcMountsContents []byte

	//go:embed filesystem_defaults/proc.net.route
	defaultProcNetRouteContents []byte
)

// controlArg Mock-controlling constants.
type controlArg string

// Arguments that control how the mocked executable will behave.
// If none are provided, the mock will copy the behaviour of the real thing.
const (
	ProStatusErr      = "UP4W_PRO_STATUS_ERR"
	ProStatusBadJSON  = "UP4W_PRO_STATUS_BAD_JSON"
	ProStatusAttached = "UP4W_PRO_STATUS_ATTACHED"

	ProAttachErr = "UP4W_PRO_ATTACH_ERR"

	ProDetachBadJSON = "UP4W_PRO_DETACH_BAD_JSON"

	ProDetachErrAlreadyDetached = "UP4W_PRO_DETACH_ERR_ALREADY_DETACHED"
	ProDetachErrGeneric         = "UP4W_PRO_DETACH_ERR_GENERIC"
	ProDetachErrNoReason        = "UP4W_PRO_DETACH_ERR_UNKNOWN"

	LandscapeEnableErr  = "UP4W_LANDSCAPE_ENABLE_ERR"
	LandscapeDisableErr = "UP4W_LANDSCAPE_DISABLE_ERR"

	WslpathErr              = "UP4W_WSLPATH_ERR"
	WslpathUnmountedShare   = "UP4W_WSLPATH_UNMOUNTED_SHARE"
	WslpathBadOutput        = "UP4W_WSLPATH_BAD_OUTPUT"
	WslpathIncompleteOutput = "UP4W_WSLPATH_INCOMPLETE_OUTPUT"
	EmptyUserprofileEnvVar  = "UP4W_EMPTY_USERPROFILE_ENV_VAR"

	CmdExeErr         = "UP4W_CMDEXE_ERR"
	CmdExeEncodingErr = "UP4W_CMD_ENCODING_ERR"

	WslInfoErr   = "UP4W_WSLINFO_ERR"
	WslInfoIsNAT = "UP4W_WSLINFO_IS_NAT"

	// FileSystemRoot contains the path to the mocked filesystem root.
	FileSystemRoot = "UP4W_FILE_SYSTEM_ROOT"
)

const (
	// wslpathDistroName indicates what is the name of the distro to the mock wslpath so that
	// it can generate the \\wsl.localhost\<DISTRONAME>\ path.
	//
	// We cannot rely on WSL_DISTRO_NAME because one of the mock options disables it.
	wslpathDistroName = "UP4W_WSLPATH_DISTRONAME"

	// mockExecutable is an environement variable used so the mock executables now they need to
	// be executed instead of being ignored as faux tests.
	mockExecutable = "UP4W_MOCK_EXECUTABLE"
)

// MockSystem sets up a few mocks:
// - filesystem and mock executables for wslpath, pro.
func MockSystem(t *testing.T) (*system.System, *SystemMock) {
	t.Helper()

	u, err := user.Current()
	require.NoError(t, err, "Setup: could not get current user")

	distroHostname := "TEST_DISTRO_HOSTNAME"
	mock := &SystemMock{
		FsRoot:                  MockFilesystemRoot(t),
		WslDistroName:           "TEST_DISTRO",
		DistroHostname:          &distroHostname,
		WslDistroNameEnvEnabled: true,
		LandscapeGroupGID:       u.Gid,
		controlArgs:             make(map[controlArg]struct{}),
	}

	return system.New(system.WithTestBackend(mock)), mock
}

// DefaultPublicDir is the location where a mocked system will expect the addr file to be located,
// and its containing directory will be created in New().
func (m *SystemMock) DefaultPublicDir() string {
	return m.Path(defaultPublicDir)
}

// SetControlArg adds control arguments to the mock executables.
func (m *SystemMock) SetControlArg(arg controlArg) {
	m.extraEnv = append(m.extraEnv, fmt.Sprintf("%s=1", arg))
	m.controlArgs[arg] = struct{}{}
}

// Path prepends FsRoot to a path.
func (m *SystemMock) Path(path ...string) string {
	path = append([]string{m.FsRoot}, path...)
	return filepath.Join(path...)
}

// Hostname returns a mock hostname.
func (m SystemMock) Hostname() (string, error) {
	if m.DistroHostname == nil {
		return "", errors.New("mock hostname error")
	}
	return *m.DistroHostname, nil
}

// GetenvWslDistroName mocks os.GetEnv("WSL_DISTRO_NAME").
func (m *SystemMock) GetenvWslDistroName() string {
	if m.WslDistroNameEnvEnabled {
		return m.WslDistroName
	}
	return ""
}

// GetenvUserProfileDir mocks os.GetEnv("WSL2_USER_PROFILE").
func (m *SystemMock) GetenvUserProfileDir() string {
	if m.UserProfileDirEnvEnabled {
		return m.UserProfileDirEnv
	}
	return ""
}

// LookupGroup mocks the user.LookupGroup function.
func (m *SystemMock) LookupGroup(name string) (*user.Group, error) {
	if name != "landscape" {
		return nil, fmt.Errorf("mock does not support group %q", name)
	}

	if m.LandscapeGroupGID == "" {
		return nil, user.UnknownGroupError(name)
	}

	return &user.Group{
		Gid:  m.LandscapeGroupGID,
		Name: name,
	}, nil
}

// mockExec returns a command that re-invokes the current test binary to run the named faux test,
// rather than spawning `go test` (which would require a compilation step).
//
// The invocation is:
//
//	<self> -test.run=^<FAUX_TEST>$ [-- <ARGS...>]
//
// The environment controls the behaviour of the mock, and FAUX_TEST is the name of a Test* function
// that mocks the behaviour of the executable. The ARGS are the arguments that would be passed to
// the real binary, in this case being passed to the mocked one.
//
// The faux test is in charge of interpreting the environment and the args.
//
// In order to make the mock work, the faux test needs to be defined in the test module,
// see the documentation on ProMock for an example.
func (m *SystemMock) mockExec(ctx context.Context, fauxTestName string, argv ...string) *exec.Cmd {
	if !testing.Testing() {
		panic("mockExec can only be used within a test")
	}

	self, err := os.Executable()
	if err != nil {
		panic(fmt.Sprintf("mockExec: could not get current executable: %v", err))
	}

	// Switches
	env := append(os.Environ(), m.extraEnv...)
	env = append(env,
		fmt.Sprintf("%s=1", mockExecutable),                      // Ensures the faux test is not skipped
		fmt.Sprintf("%s=%s", wslpathDistroName, m.WslDistroName), // Informs the faux tests what the mock distro name is
		fmt.Sprintf("%s=%s", FileSystemRoot, m.FsRoot),           // Indicates where the mock filesystem is
	)

	args := []string{fmt.Sprintf("-test.run=^%s$", fauxTestName), "--"}
	args = append(args, argv...)

	//#nosec G204 // This is test code with controlled inputs.
	cmd := exec.CommandContext(ctx, self, args...)
	cmd.Env = env
	return cmd
}

// ProExecutable mocks `pro $args...`.
func (m *SystemMock) ProExecutable(ctx context.Context, args ...string) *exec.Cmd {
	return m.mockExec(ctx, "TestWithProMock", args...)
}

// LandscapeConfigExecutable mocks `landscape-config $q`.
func (m *SystemMock) LandscapeConfigExecutable(ctx context.Context, args ...string) *exec.Cmd {
	return m.mockExec(ctx, "TestWithLandscapeConfigMock", args...)
}

// WslpathExecutable mocks `wslpath $args...`.
func (m *SystemMock) WslpathExecutable(ctx context.Context, args ...string) *exec.Cmd {
	return m.mockExec(ctx, "TestWithWslPathMock", args...)
}

// WslinfoExecutable mocks `wslinfo $args...`.
func (m *SystemMock) WslinfoExecutable(ctx context.Context, args ...string) *exec.Cmd {
	return m.mockExec(ctx, "TestWithWslInfoMock", args...)
}

type exitCode int

const (
	exitOk       exitCode = 0  // Mock returns 0
	exitBadUsage exitCode = 5  // Mock was misused
	exitError    exitCode = 99 // Mock returns error as instructed
)

// ProMock mocks the executable for `pro`.
// Add it to your package_test with:
//
//	func TestWithProMock(t *testing.T) { testutils.ProMock(t) }
//
//nolint:thelper // This is a faux test used to mock the executable `pro`
func ProMock(t *testing.T) {
	if t.Name() != "TestWithProMock" {
		panic("The ProMock faux test must be named TestWithProMock")
	}

	mockMain(t, func(argv []string) exitCode {
		if len(argv) == 0 {
			fmt.Fprintln(os.Stderr, "Pro command expects a verb")
			return exitBadUsage
		}

		switch argv[0] {
		case "status":
			if envExists(ProStatusErr) {
				return exitError
			}

			if envExists(ProStatusBadJSON) {
				fmt.Fprintln(os.Stdout, "invalid\nJSON")
				return exitOk
			}

			fmt.Fprintf(os.Stdout, `{"attached": %t, "anotherfield": "potato"}%s`, envExists(ProStatusAttached), "\n")
			return exitOk

		case "attach":
			// We require --attach-config <path> and --format=json. Positional token is not accepted.
			var configPath string
			hasFormatJSON := false
			for i := 1; i < len(argv); i++ {
				switch argv[i] {
				case "--format=json":
					hasFormatJSON = true
				case "--attach-config":
					if i+1 >= len(argv) {
						fmt.Fprintln(os.Stderr, "Flag --attach-config requires an argument")
						return exitBadUsage
					}
					configPath = argv[i+1]
					i++
				default:
					if strings.HasPrefix(argv[i], "--attach-config=") {
						configPath = strings.TrimPrefix(argv[i], "--attach-config=")
					} else {
						// Positional token or unexpected argument
						fmt.Fprintf(os.Stderr, "Unexpected argument %q for attach\n", argv[i])
						return exitBadUsage
					}
				}
			}

			if !hasFormatJSON || configPath == "" {
				fmt.Fprintln(os.Stderr, "Attach requires --attach-config and --format=json")
				return exitBadUsage
			}

			// Proving that this executable has run
			root := os.Getenv(FileSystemRoot)
			if root == "" {
				fmt.Fprintf(os.Stderr, "Missing environment variable %s\n", FileSystemRoot)
				return exitBadUsage
			}

			// Validate config file exists and contains valid YAML with non-empty token
			cfgFile := configPath
			if !filepath.IsAbs(cfgFile) {
				cfgFile = filepath.Join(root, cfgFile)
			}
			//#nosec G703 // We control the inputs because this mock is only executed in tests.
			cfgBytes, err := os.ReadFile(cfgFile)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Could not read attach config file %q: %v\n", cfgFile, err)
				return exitBadUsage
			}

			var payload struct {
				Token string `yaml:"token"`
			}
			if err := yaml.Unmarshal(cfgBytes, &payload); err != nil || payload.Token == "" {
				fmt.Fprintf(os.Stderr, "Invalid attach config YAML in %q: missing or invalid token\n", cfgFile)
				return exitBadUsage
			}

			if envExists(ProAttachErr) {
				fmt.Fprintln(os.Stdout, `{"message": "This error is produced by a mock instructed to fail on pro attach", "message_code": "mock_error"}`)
				return exitError
			}

			p := filepath.Join(root, ".pro-attached")
			//#nosec G703 // We control the inputs because this mock is only executed in tests.
			if err := os.WriteFile(p, []byte{}, 0600); err != nil {
				fmt.Fprintf(os.Stderr, "Error: could not write file: %v", err)
			}

			return exitOk

		case "detach":
			if envExists(ProDetachBadJSON) {
				fmt.Fprintln(os.Stdout, "invalid\nJSON")
				if envExists(ProDetachErrAlreadyDetached) || envExists(ProDetachErrNoReason) || envExists(ProDetachErrGeneric) {
					return exitError
				}
				return exitOk
			}

			if envExists(ProDetachErrAlreadyDetached) {
				fmt.Fprintln(os.Stdout, `{"errors": [{"message": "This machine is not attached to an Ubuntu Pro subscription.\nSee https://ubuntu.com/pro", "message_code": "unattached", "service": null, "type": "system"}]}`)
				return exitError
			}

			if envExists(ProDetachErrNoReason) {
				fmt.Fprintln(os.Stdout, `{"errors": []}`)
				return exitError
			}

			if envExists(ProDetachErrGeneric) {
				fmt.Fprintln(os.Stdout, `{"errors": [{"message": "This error is produced by a mock instructed to fail on pro detach", "message_code": "mock_error"}]}`)
				return exitError
			}

			// Proving that this executable has run
			root := os.Getenv(FileSystemRoot)
			if root == "" {
				fmt.Fprintf(os.Stderr, "Missing environment variable %s\n", FileSystemRoot)
				return exitBadUsage
			}

			p := filepath.Join(root, ".pro-detached")
			//#nosec G703 // We control the inputs because this mock is only executed in tests.
			if err := os.WriteFile(p, []byte{}, 0600); err != nil {
				fmt.Fprintf(os.Stderr, "Error: could not write file: %v", err)
			}

			return exitOk
		default:
			fmt.Fprintf(os.Stderr, "Unknown verb %q", argv[0])
			return exitBadUsage
		}
	})
}

// LandscapeConfigMock mocks the executable for `landscape-config`.
// Add it to your package_test with:
//
//	func TestWithLanscapeConfigExeMock(t *testing.T) { testutils.LanscapeConfigMock(t) }
//
//nolint:thelper // This is a faux test used to mock the executable `cmd.exe`
func LandscapeConfigMock(t *testing.T) {
	if t.Name() != "TestWithLandscapeConfigMock" {
		panic("The LandscapeConfigMock faux test must be named TestWithLandscapeConfigMock")
	}

	mockMain(t, func(argv []string) exitCode {
		switch len(argv) {
		case 0:
			fmt.Fprintln(os.Stderr, "Mock expected arguments")
			return exitBadUsage
		case 1:
			// landscape-config --disable
			if argv[0] != "--disable" {
				fmt.Fprintf(os.Stderr, "Mock not implemented for arg %q\n", argv[0])
				return exitBadUsage
			}

			if envExists(LandscapeDisableErr) {
				fmt.Fprintln(os.Stderr, "Disable: Mock error")
				return exitError
			}

			root := os.Getenv(FileSystemRoot)
			if root == "" {
				fmt.Fprintf(os.Stderr, "Missing environment variable %s\n", FileSystemRoot)
				return exitBadUsage
			}

			// Proving that this executable has run
			p := filepath.Join(root, ".landscape-disabled")
			//#nosec G703 // We control the inputs because this mock is only executed in tests.
			if err := os.WriteFile(p, []byte{}, 0600); err != nil {
				fmt.Fprintf(os.Stderr, "Error: could not write file: %v", err)
			}

			return exitOk
		case 4:
			// landscape-config [--config|-c] FILENAME --silent --register-if-needeed
			if argv[0] != "-c" && argv[0] != "--config" {
				fmt.Fprintf(os.Stderr, "Mock not implemented for arg %q\n", argv[0])
				return exitBadUsage
			}

			if argv[2] != "--silent" {
				fmt.Fprintf(os.Stderr, "Mock not implemented for arg %q\n", argv[2])
				return exitBadUsage
			}

			if argv[3] != "--register-if-needed" {
				fmt.Fprintf(os.Stderr, "Mock not implemented for arg %q\n", argv[3])
				return exitBadUsage
			}

			if envExists(LandscapeEnableErr) {
				fmt.Fprintln(os.Stderr, "Enable: Mock error")
				return exitError
			}

			root := os.Getenv(FileSystemRoot)
			if root == "" {
				fmt.Fprintf(os.Stderr, "Missing environment variable %s\n", FileSystemRoot)
				return exitBadUsage
			}

			path := filepath.Join(root, argv[1])
			//#nosec G703 // We control the inputs because this mock is only executed in tests.
			stat, err := os.Stat(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Could not read config file %q: %v\n", path, err)
				return exitError
			}

			if stat.IsDir() {
				fmt.Fprintf(os.Stderr, "Could not read config file %q (it's a directory)\n", path)
				return exitError
			}

			if stat.Mode()|0004 == 0 {
				fmt.Fprintf(os.Stderr, "Could not read config file %q (no read access for Landscape)\n", path)
				return exitError
			}

			// Proving that this executable has run
			//#nosec G703 // We control the inputs because this mock is only executed in tests.
			config, err := os.ReadFile(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: could not read file: %v", err)
			}

			p := filepath.Join(root, ".landscape-enabled")
			//#nosec G703 // We control the inputs because this mock is only executed in tests.
			if err := os.WriteFile(p, config, 0600); err != nil {
				fmt.Fprintf(os.Stderr, "Error: could not write file: %v", err)
			}

			return exitOk
		default:
			fmt.Fprintf(os.Stderr, "Mock not implemented for args %q\n", argv)
			return exitBadUsage
		}
	})
}

// WslPathMock mocks the executable for `wslpath`.
// Add it to your package_test with:
//
//	func TestWithWslPathMock(t *testing.T) { testutils.WslPathMock(t) }
//
//nolint:thelper // This is a faux test used to mock the executable `wslpath`
func WslPathMock(t *testing.T) {
	if t.Name() != "TestWithWslPathMock" {
		panic("The WslPathMock faux test must be named TestWithWslPathMock")
	}

	mockMain(t, func(argv []string) exitCode {
		if len(argv) != 2 {
			fmt.Fprintf(os.Stderr, "Mock not implemented for args %q\n", argv)
			return exitBadUsage
		}

		switch argv[0] {
		case "-w":
			fallthrough
		case "-wa":
			if envExists(WslpathErr) {
				return exitError
			}

			if argv[1] != "/" {
				fmt.Fprintf(os.Stderr, "Mock not implemented for args %q\n", argv)
				return exitBadUsage
			}

			if !envExists(wslpathDistroName) {
				fmt.Fprintf(os.Stderr, "Missing env %q", wslpathDistroName)
				return exitBadUsage
			}

			if envExists(WslpathBadOutput) {
				fmt.Fprintf(os.Stdout, "Bad output\r\nBad\toutput\r\n")
				return exitOk
			}

			if envExists(WslpathIncompleteOutput) {
				fmt.Fprint(os.Stdout, "\\\\wsl.localhost\\\n")
				return exitOk
			}

			fmt.Fprintf(os.Stdout, `\\wsl.localhost\%s\%s`, os.Getenv(wslpathDistroName), "\n")
			return exitOk

		case "-u":
			fallthrough
		case "-ua":
			if envExists(WslpathErr) {
				return exitError
			}

			// Real wslpath fails on Linux paths and unmounted shares alike, printing only the argument.
			if (strings.HasPrefix(argv[1], "/") && !strings.HasPrefix(argv[1], "//")) || (envExists(WslpathUnmountedShare) && (strings.HasPrefix(argv[1], `\\`) || strings.HasPrefix(argv[1], "//"))) {
				fmt.Fprintf(os.Stderr, "wslpath: %s\n", argv[1])
				return exitError
			}

			// That's what wslpath returns when it's called with -ua followed by an empty string.
			cwd, err := os.Getwd()
			if err != nil {
				fmt.Fprintf(os.Stderr, "Could not get current working directory: %v", err)
			}

			stdout, ok := map[string]string{
				windowsUserProfileDir:                linuxUserProfileDir,
				`D:\Users\TestUser\certificate`:      filepath.Join(defaultWindowsMount, "Users/TestUser/certificate"),
				`\\server\mounted-share\certificate`: "/mnt/mounted-share/certificate",
				"//server/mounted-share/certificate": "/mnt/mounted-share/certificate",
				"D:/Users/TestUser/certificate":      filepath.Join(defaultWindowsMount, "Users/TestUser/certificate"),
				"":                                   cwd,
			}[argv[1]]

			if !ok {
				fmt.Fprintf(os.Stderr, "Mock not implemented for args %q\n", argv)
				return exitBadUsage
			}

			if envExists(WslpathBadOutput) {
				fmt.Fprintf(os.Stdout, "Bad output\r\nBad\toutput\r\n")
				return exitOk
			}

			fmt.Fprintf(os.Stdout, "%s\r\n", stdout)
			return exitOk

		default:
			fmt.Fprintf(os.Stderr, "Mock not implemented for args %q\n", argv)
			return exitBadUsage
		}
	})
}

// WslInfoMock mocks the executable for `wslinfo`.
// Add it to your package_test with:
//
//	func TestWithWslInfoMock(t *testing.T) { testutils.WslInfoMock(t) }
//
//nolint:thelper // This is a faux test used to mock the executable `wslinfo`
func WslInfoMock(t *testing.T) {
	if t.Name() != "TestWithWslInfoMock" {
		panic("The WslInfoMock faux test must be named TestWithWslInfoMock")
	}

	mockMain(t, func(argv []string) exitCode {
		if len(argv) != 2 {
			fmt.Fprintf(os.Stderr, "Mock not implemented for args %q\n", argv)
			return exitBadUsage
		}

		if argv[0] != "--networking-mode" {
			fmt.Fprintf(os.Stderr, "Mock not implemented for args %q\n", argv)
			return exitBadUsage
		}

		if argv[1] != "-n" {
			fmt.Fprintf(os.Stderr, "Mock not implemented for args %q\n", argv)
			return exitBadUsage
		}

		if envExists(WslInfoErr) {
			return exitError
		}

		if envExists(WslInfoIsNAT) {
			fmt.Fprintln(os.Stdout, "nat")
			return exitOk
		}

		fmt.Fprintln(os.Stdout, "other")
		return exitOk
	})
}

func envExists(arg controlArg) bool {
	return os.Getenv(string(arg)) != ""
}

// mockMain performs boilerplate to mock the main function:
//
//   - ensures all paths end in os.Exit
//
//   - reparses os.Args as:
//
//     <self> -test.run=^$testName [-- argv...]
//
//nolint:thelper // This is not a real test
func mockMain(t *testing.T, f func(argv []string) exitCode) {
	if !envExists(mockExecutable) {
		t.Skip("Skipped because it is not a real test, but rather a mocked executable")
	}

	var argv []string
	begin := slices.Index(os.Args, "--")
	if begin != -1 {
		argv = os.Args[begin+1:]
	}

	exit := int(f(argv))
	syscall.Exit(exit)
}

// MockFilesystemRoot sets up a skelleton filesystem with files used by the wsl-pro-service and returns
// its root dir.
func MockFilesystemRoot(t *testing.T) (rootDir string) {
	t.Helper()

	rootDir = t.TempDir()

	// Mock /etc/
	err := os.MkdirAll(filepath.Join(rootDir, "etc"), 0750)
	require.NoError(t, err, "Setup: could not create mock /etc/")

	err = os.WriteFile(filepath.Join(rootDir, "etc/os-release"), defaultOsReleaseContents, 0600)
	require.NoError(t, err, "Setup: could not write mock /etc/os-release")

	// Mock /proc/
	err = os.MkdirAll(filepath.Join(rootDir, "/proc"), 0750)
	require.NoError(t, err, "Setup: could not create mock /proc/")

	err = os.WriteFile(filepath.Join(rootDir, "/proc/mounts"), defaultProcMountsContents, 0600)
	require.NoError(t, err, "Setup: could not write mock /proc/mounts")

	err = os.Mkdir(filepath.Join(rootDir, "/proc/net"), 0750)
	require.NoError(t, err, "Setup: could not create mock /proc/net/")

	err = os.WriteFile(filepath.Join(rootDir, "/proc/net/route"), defaultProcNetRouteContents, 0600)
	require.NoError(t, err, "Setup: could not write mock /proc/mounts")

	// Mock Windows FS
	publicDir := filepath.Join(rootDir, defaultPublicDir)
	err = os.MkdirAll(publicDir, 0750)
	require.NoErrorf(t, err, "Setup: could not create mock %s", publicDir)

	system32 := filepath.Join(rootDir, defaultWindowsMount, "WINDOWS/system32")
	err = os.MkdirAll(system32, 0750)
	require.NoError(t, err, "Setup: could not create mock system32")

	err = os.WriteFile(filepath.Join(system32, "cmd.exe"), []byte{}, 0600)
	require.NoError(t, err, "Setup: could not write mock cmd.exe")

	return rootDir
}
