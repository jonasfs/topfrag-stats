package game

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

func TestWeaponIcon(t *testing.T) {
	dir := t.TempDir()
	writeVPK(t, dir, []file{
		{ext: "vsvg_c", dir: weaponDir, name: "ak47", data: resource("<svg>ak</svg>")},
		{ext: "vsvg_c", dir: "panorama/images/icons/ui", name: "kill", data: resource("<svg>skull</svg>")},
		{ext: "vsvg_c", dir: "panorama/images/icons/ui", name: "other", data: resource("<svg>other</svg>")},
		{ext: "vsvg_c", dir: iconDir, name: "map_icon_awp", data: resource("<svg>map</svg>")},
	})
	if got, err := WeaponIcon(dir, "weapon_AK47"); err != nil || string(got) != "<svg>ak</svg>" {
		t.Errorf("ak47 = %q, %v", got, err)
	}
	if got, err := WeaponIcon(dir, "ui_kill"); err != nil || string(got) != "<svg>skull</svg>" {
		t.Errorf("ui_kill = %q, %v", got, err)
	}
	for _, name := range []string{"awp", "", "../ak47", "kill", "other"} {
		if _, err := WeaponIcon(dir, name); !errors.Is(err, ErrNoWeaponIcon) {
			t.Errorf("WeaponIcon(%q) error = %v; want ErrNoWeaponIcon", name, err)
		}
	}
}

// TestWeaponIconRealInstall reads every gun's icon from a real CS2 install (TFPARSER_TEST_CS2).
func TestWeaponIconRealInstall(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_CS2")
	if dir == "" {
		t.Skip("TFPARSER_TEST_CS2 not set")
	}
	for _, name := range []string{"glock", "hkp2000", "usp_silencer", "elite", "p250", "tec9", "fiveseven", "cz75a",
		"deagle", "revolver", "mac10", "mp9", "mp7", "mp5sd", "ump45", "p90", "bizon", "nova", "xm1014", "sawedoff",
		"mag7", "m249", "negev", "galilar", "famas", "ak47", "m4a1", "m4a1_silencer", "ssg08", "sg556", "aug", "awp",
		"g3sg1", "scar20", "ui_elimination", "ui_kill", "ui_kill_headshot", "ui_premier", "ui_competitive", "ui_wingman", "ui_casual", "ui_bomb", "ui_defused", "ui_time", "ui_headshot", "ui_wallbang", "ui_steam"} {
		svg, err := WeaponIcon(dir, name)
		if err != nil || !bytes.Contains(svg, []byte("<svg")) {
			t.Errorf("WeaponIcon(%q): %d bytes, %v", name, len(svg), err)
		}
	}
}
