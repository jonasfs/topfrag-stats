// Package version holds the parser version on its own, so the daemon can compare stored parses
// with it without linking the parser and demoinfocs.
package version

// Parser is bumped by hand when what the parser extracts changes, and on every demoinfocs upgrade.
// Stored with each parse; older parses are reparsed in the background.
const Parser = 9 // 2: in-game score and enemy blind time; 3: counter-strafing; 4: Leetify's rule for it; 5: hits, bomb events and freeze time; 6: flashes, throws, positions and grenades at deaths, raw hit damage; 7: guns' first shots for the movement chart; 8: shots per gun and the victim's gun at each kill; 9: aim encounters
