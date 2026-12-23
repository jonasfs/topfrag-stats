package match

// Equipment names are CS2's icon names, e.g. "ak47", so the UI can load the matching icon.

// ItemName converts demoinfocs' display name for a piece of equipment (the same in v3 and v5) to its
// CS2 icon name. Unknown names come back as "unknown".
func ItemName(display string) string {
	if name, ok := itemNames[display]; ok {
		return name
	}
	return "unknown"
}

var itemNames = map[string]string{
	// Pistols
	"Glock-18": "glock", "P2000": "hkp2000", "USP-S": "usp_silencer", "Dual Berettas": "elite",
	"P250": "p250", "Tec-9": "tec9", "Five-SeveN": "fiveseven", "CZ75 Auto": "cz75a",
	"Desert Eagle": "deagle", "R8 Revolver": "revolver",
	// SMGs
	"MAC-10": "mac10", "MP9": "mp9", "MP7": "mp7", "MP5-SD": "mp5sd", "UMP-45": "ump45",
	"P90": "p90", "PP-Bizon": "bizon",
	// Heavy
	"Nova": "nova", "XM1014": "xm1014", "Sawed-Off": "sawedoff", "MAG-7": "mag7",
	"M249": "m249", "Negev": "negev",
	// Rifles. demoinfocs calls the M4A1-S "M4A1"; CS2's "m4a1" icon is the M4A4.
	"Galil AR": "galilar", "FAMAS": "famas", "AK-47": "ak47", "M4A4": "m4a1", "M4A1": "m4a1_silencer",
	"SSG 08": "ssg08", "SG 553": "sg556", "AUG": "aug", "AWP": "awp", "G3SG1": "g3sg1", "SCAR-20": "scar20",
	// Grenades
	"HE Grenade": "hegrenade", "Flashbang": "flashbang", "Smoke Grenade": "smokegrenade",
	"Molotov": "molotov", "Incendiary Grenade": "incgrenade", "Decoy Grenade": "decoy",
	// Other
	"Zeus x27": "taser", "Knife": "knife", "C4": "c4", "Kevlar Vest": "kevlar",
	"Kevlar + Helmet": "assaultsuit", "Defuse Kit": "defuser", "World": "world",
}

type slot int

const (
	slotOther slot = iota
	slotPrimary
	slotSecondary
	slotGrenade
)

type itemInfo struct {
	slot  slot
	price int
}

// items holds each buyable item's slot and current CS2 price. The game reports equipment values
// itself, so prices are only used for what it can't report: items dropped to teammates. Older
// CSGO prices differed slightly for a few items.
var items = map[string]itemInfo{
	"glock": {slotSecondary, 200}, "hkp2000": {slotSecondary, 200}, "usp_silencer": {slotSecondary, 200},
	"elite": {slotSecondary, 300}, "p250": {slotSecondary, 300}, "tec9": {slotSecondary, 500},
	"fiveseven": {slotSecondary, 500}, "cz75a": {slotSecondary, 500}, "deagle": {slotSecondary, 700},
	"revolver": {slotSecondary, 600},

	"mac10": {slotPrimary, 1050}, "mp9": {slotPrimary, 1250}, "mp7": {slotPrimary, 1500},
	"mp5sd": {slotPrimary, 1500}, "ump45": {slotPrimary, 1200}, "p90": {slotPrimary, 2350},
	"bizon": {slotPrimary, 1400}, "nova": {slotPrimary, 1050}, "xm1014": {slotPrimary, 2000},
	"sawedoff": {slotPrimary, 1100}, "mag7": {slotPrimary, 1300}, "m249": {slotPrimary, 5200},
	"negev": {slotPrimary, 1700}, "galilar": {slotPrimary, 1800}, "famas": {slotPrimary, 2050},
	"ak47": {slotPrimary, 2700}, "m4a1": {slotPrimary, 3100}, "m4a1_silencer": {slotPrimary, 2900},
	"ssg08": {slotPrimary, 1700}, "sg556": {slotPrimary, 3000}, "aug": {slotPrimary, 3300},
	"awp": {slotPrimary, 4750}, "g3sg1": {slotPrimary, 5000}, "scar20": {slotPrimary, 5000},

	"hegrenade": {slotGrenade, 300}, "flashbang": {slotGrenade, 200}, "smokegrenade": {slotGrenade, 300},
	"molotov": {slotGrenade, 400}, "incgrenade": {slotGrenade, 500}, "decoy": {slotGrenade, 50},

	"taser": {slotOther, 200},
}

// Slots of items in a stored loadout, for rebuilding an Economy (primary, secondary, grenades) from
// the loadout rows.
const (
	SlotOther     = int(slotOther)
	SlotPrimary   = int(slotPrimary)
	SlotSecondary = int(slotSecondary)
	SlotGrenade   = int(slotGrenade)
)

// IsGrenade reports whether an item, by its CS2 icon name, is a grenade.
func IsGrenade(name string) bool { return items[name].slot == slotGrenade }

// ItemSlot returns the slot of an item, by its CS2 icon name.
func ItemSlot(name string) int { return int(items[name].slot) }
