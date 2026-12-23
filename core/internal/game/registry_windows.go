package game

import "golang.org/x/sys/windows/registry"

// registrySteamPath reads where Steam is installed, as Steam records it.
func registrySteamPath() []string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	if p, _, err := k.GetStringValue("SteamPath"); err == nil && p != "" {
		return []string{p}
	}
	return nil
}
