package launcher

import "fmt"

const (
	windowsSettingsPrivacy           = "ms-settings:privacy"
	windowsSettingsPrivacyMicrophone = "ms-settings:privacy-microphone"
	windowsSettingsGraphicsCapture   = "ms-settings:privacy-graphicscaptureprogrammatic"
	windowsSettingsAppsFeatures      = "ms-settings:appsfeatures"
	windowsSettingsStartupApps       = "ms-settings:startupapps"

	macOSSettingsAccessibility   = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	macOSSettingsInputMonitoring = "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent"
)

// resolveWindowsSettingsURI maps an allowlisted settings target to a fixed Windows ms-settings: URI.
// It uses a strict positive allowlist and never accepts arbitrary URLs, flags, or shell input.
func resolveWindowsSettingsURI(target string) (string, bool) {
	switch target {
	case "microphone":
		return windowsSettingsPrivacyMicrophone, true
	case "screen":
		return windowsSettingsGraphicsCapture, true
	case "privacy":
		return windowsSettingsPrivacy, true
	case "apps", "install_location":
		return windowsSettingsAppsFeatures, true
	case "startup":
		return windowsSettingsStartupApps, true
	case "accessibility", "input_monitoring", "execution":
		return windowsSettingsPrivacy, true
	default:
		return "", false
	}
}

func isAllowlistedWindowsSettingsURI(uri string) bool {
	switch uri {
	case windowsSettingsPrivacy,
		windowsSettingsPrivacyMicrophone,
		windowsSettingsGraphicsCapture,
		windowsSettingsAppsFeatures,
		windowsSettingsStartupApps:
		return true
	default:
		return false
	}
}

// resolveMacOSSettingsURI maps an allowlisted settings target to a fixed macOS System Settings URI.
func resolveMacOSSettingsURI(target string) (string, bool) {
	switch target {
	case "accessibility":
		return macOSSettingsAccessibility, true
	case "input_monitoring":
		return macOSSettingsInputMonitoring, true
	default:
		return "", false
	}
}

// resolveOSExecutionSettingsURI validates target against the strict positive allowlist for goos
// and returns the platform URI to launch (or "" with nil error on unsupported desktop platforms).
func resolveOSExecutionSettingsURI(goos, target string) (string, error) {
	switch goos {
	case "darwin":
		uri, ok := resolveMacOSSettingsURI(target)
		if !ok {
			return "", fmt.Errorf("launcher: unsupported OS execution settings target %q", target)
		}
		return uri, nil
	case "windows":
		uri, ok := resolveWindowsSettingsURI(target)
		if !ok {
			return "", fmt.Errorf("launcher: unsupported OS execution settings target %q", target)
		}
		return uri, nil
	default:
		if _, ok := resolveWindowsSettingsURI(target); !ok {
			return "", fmt.Errorf("launcher: unsupported OS execution settings target %q", target)
		}
		return "", nil
	}
}
