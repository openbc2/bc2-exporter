package main

// Terrain step: the per-map values (expect.*, terrain_*, section_a_meaning) live in maps/<map>.json; only generic defaults stay here.

const defaultSectionAMeaning = "not established. Same grid and row order as the heights; tests.footprint_cells_below_128 relates low values to object footprints. Candidate only: a DepthFiles DBX field (see terrain_data and heightfield_data); no test separates depth from any other mask."

const defaultJoiningNote = "Wording from the Arica export, structural part only: a tile's last sample is compared with the neighbour's first sample in the source (verification.seams has this map's numbers). " +
	"If they are equal, the neighbour's first row closes the gap at the same height: a level strip one cell wide. The spacing is extent/res, not extent/(res-1) (contact_control compares both). " +
	"Edge-line and step numbers: verification.seams; nothing here is asserted for this map without those numbers."

const defaultContactExpected = "no expectation for this map (Arica: vegetation median about -0.003 m, within_1m about 0.96)"
