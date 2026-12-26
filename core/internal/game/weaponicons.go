package game

import (
	"errors"
	"path/filepath"
	"strings"
)

// Weapon icons come from the user's CS2 install, like the map badges and rank icons: white
// silhouettes in panorama/images/icons/equipment/<name>.vsvg_c, named as the kill feed names guns
// ("ak47", "m4a1_silencer"). Valve's art isn't shipped with the app.

// ErrNoWeaponIcon means CS2 has no icon for this weapon name.
var ErrNoWeaponIcon = errors.New("no icon for this weapon")

const weaponDir = "panorama/images/icons/equipment"

// uiIcons are the icons of CS2's round history, kill feed and game modes, served with the weapons' under these
// names, which no weapon has.
var uiIcons = map[string]string{
	"panorama/images/icons/ui/kill":          "ui_kill",
	"panorama/images/icons/ui/kill_headshot": "ui_kill_headshot",
	"panorama/images/icons/ui/elimination":   "ui_elimination",
	// What CS2 shows for Premier in its scoreboard; "premier" is the word on a plate.
	"panorama/images/icons/ui/competitive_teams":    "ui_premier",
	"panorama/images/icons/ui/competitive":          "ui_competitive",
	"panorama/images/icons/ui/scrimcomp2v2":         "ui_wingman",
	"panorama/images/icons/ui/casual":               "ui_casual",
	"panorama/images/icons/ui/bomb_c4":              "ui_bomb",
	"panorama/images/icons/ui/defuser_white":        "ui_defused",
	"panorama/images/icons/ui/clock":                "ui_time",
	"panorama/images/icons/ui/steam_logo_white":     "ui_steam",
	"panorama/images/hud/deathnotice/icon_headshot": "ui_headshot",
	"panorama/images/hud/deathnotice/penetrate":     "ui_wallbang",
}

// WeaponIcon returns the SVG icon of a weapon or item by its CS2 icon name ("ak47", "awp",
// "hegrenade") from CS2's game/csgo folder.
func WeaponIcon(csgo, weapon string) ([]byte, error) {
	name := strings.ToLower(strings.TrimPrefix(weapon, "weapon_"))
	if name == "" || strings.ContainsAny(name, `./\`) {
		return nil, ErrNoWeaponIcon
	}
	dirFile := filepath.Join(csgo, "pak01_dir.vpk")
	idx, err := loadIconIndex(dirFile)
	if err != nil {
		return nil, err
	}
	e, ok := idx.weapons[name]
	if !ok {
		return nil, ErrNoWeaponIcon
	}
	svg, err := readSVG(csgo, dirFile, e)
	if errors.Is(err, ErrNoMapIcon) {
		return nil, ErrNoWeaponIcon
	}
	return svg, err
}
