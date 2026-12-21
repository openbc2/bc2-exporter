package main

import "fmt"

// fxDestructionEffects are the effect partitions that the Arica destruction export (arica/destruction/parts.json) names:
// part state effects (assets[].parts[].states[].effects) and blueprint effectComponents. Source: parts.json `effects` minus the
// sound templates (see fxDestructionSkipped). The key in effects.json is the last component (= the name in parts.json).
var fxDestructionEffects = []string{
	"effects/destruction/generic/object/debris/construction/effect_brick_m_01",
	"effects/destruction/generic/house/debris/effect_bricks_red_01",
	"effects/destruction/generic/object/debris/construction/effect_concreteblock_m_01",
	"effects/destruction/generic/object/effect_destruction_object_l_01",
	"effects/destruction/generic/object/effect_destruction_object_m_01",
	"effects/destruction/generic/object/effect_destruction_object_s_01",
	"effects/destruction/generic/object/effect_destruction_object_xl_01",
	"effects/destruction/generic/house/smoke/effect_destructionsmoke_heavy_01",
	"effects/destruction/generic/house/smoke/effect_destructionsmoke_light_01",
	"effects/destruction/generic/glass/effect_glassbreakwindow_01",
	"effects/destruction/generic/house/debris/effect_mec_brickblocks_gray",
	"effects/destruction/generic/object/debris/metal/effect_metalbars_m_01",
	"effects/destruction/generic/house/debris/effect_metalplates_grey_01",
	"effects/destruction/generic/object/debris/metal/effect_metalplates_m_01",
	"effects/destruction/generic/object/debris/metal/effect_metalrods_m_01",
	"effects/destruction/generic/object/debris/metal/effect_metalshards_m_01",
	"fx/destruction/specific/objects/castleruins/effect_stoneblock_01",
	"effects/destruction/generic/vehicles/effect_vehiclepartdestruction_l_01",
	"effects/destruction/generic/vehicles/effect_vehiclepartdestruction_m_01",
	"effects/destruction/specific/street_objects/watertower_t01v01_br/effect_watertower_t01v01_br_tankdestruction_01",
	"effects/destruction/generic/house/debris/effect_woodbeams_brown_01",
	"effects/destruction/generic/house/debris/effect_woodboards_brown_01",
	"effects/destruction/generic/object/debris/wood/effect_woodenbeam_brown_01",
	"effects/destruction/generic/object/debris/wood/effect_woodenbeam_grey_01",
	"effects/destruction/generic/object/debris/wood/effect_woodenboard_brown_01",
	"effects/destruction/generic/object/debris/wood/effect_woodenboard_grey_01",
	"effects/destruction/generic/object/debris/wood/effect_woodensplinter_brown_01",
	"effects/destruction/generic/house/debris/wood/effect_woodensplinter_grey_01",
	"fx/ambient/generic/objects/burning_oilbarrel/fx_burningoilbarrel_fire",
	"fx/destruction/specific/objects/guardtower/fx_desctruction_guardtower_metalsheets",
	"fx/destruction/generic/objects/glass/fx_destruct_glasswindow_02",
	"fx/destruction/specific/objects/guard_hut/fx_destruction_concreteblocks",
	"fx/destruction/specific/objects/guard_hut/fx_destruction_destructionsmoke_heavy",
	"fx/destruction/specific/objects/guard_hut/fx_destruction_destructionsmoke_light",
	"fx/destruction/specific/objects/guard_hut/fx_destruction_metalplates",
	"fx/destruction/generic/objects/microdestruction/concrete/fx_destruction_microdest_concrete",
	"fx/destruction/generic/objects/microdestruction/wood/fx_destruction_microdest_wood",
	"fx/explostions/gasexplosions/fx_gasexplosion_s",
	"fx/destruction/generic/house/housecollapse/fx_house_collapse",
	"fx/ambient/generic/house/debrissmoke/fx_housedebrissmoke_area_m",
	"fx/ambient/generic/house/debrissmoke/fx_housedebrissmoke_l",
	"fx/ambient/generic/house/debrissmoke/fx_housedebrissmoke_m",
	"fx/ambient/generic/house/debrissmoke/fx_housedebrissmoke_s",
	"fx/ambient/generic/house/fire/fx_housefire_m",
	"fx/ambient/generic/house/fire/fx_housefire_s",
	"fx/firesmoke/smokepillardense/fx_smokepillardense_silo_l",
	// state effects of the assets destrpack.go adds for their health-state effects (shop windows, signs, fences, ...; not trees)
	"effects/destruction/generic/object/debris/construction/effect_concreteblock_s_01",
	"effects/destruction/generic/object/debris/construction/effect_concreteshards_s_01",
	"effects/destruction/specific/street_objects/barriersandbag_t01v01_br/effect_destruction_01",
	"effects/impacts/dirt/effect_destruction_dirt_m_01",
	"effects/destruction/generic/glass/effect_glassbreakwindshield_01",
	"effects/destruction/generic/object/debris/metal/effect_metalfence_m_01",
	"effects/destruction/generic/object/debris/metal/effect_metalsheets_m_01",
	"effects/destruction/generic/object/debris/metal/effect_metalwire_m_01",
	"effects/destruction/generic/object/effect_nonexplosive_destruction_object_m_01",
	"effects/destruction/generic/object/debris/wood/effect_woodensplinter_fresh_01",
	"fx/destruction/generic/objects/sand/fx_destruction_sandbag",
}

// fxDestructionSkipped are names in parts.json `effects` that are sound templates, not particle effects (no emitters).
var fxDestructionSkipped = []string{
	"bfbc2_ambient_object_barrackruin", "bfbc2_ambient_object_factory", "bfbc2_ambient_object_guard_hut",
	"bfbc2_ambient_object_guardtower", "bfbc2_ambient_object_house_06_8x8", "bfbc2_ambient_object_house_07_12x12",
	"bfbc2_ambient_object_loadingcrane", "bfbc2_ambient_object_propanetank", "bfbc2_ambient_object_storeroom",
	"bfbc2_ambient_object_vehicleshed", "bfbc2_ambient_object_warehouse", "bfbc2_ambient_object_watertower",
	"guardtower_destruction",
	"bfbc2_ambient_object_busswreck", "bfbc2_ambient_object_carwreck", "bfbc2_ambient_object_truck_wrecked",
}

// destructionRegister registers the destruction effects for effects.json (the same useEffect path as the weapon effects).
func (r *fxrustRun) destructionRegister() error {
	for _, part := range fxDestructionEffects {
		// useEffect takes "partition/guid"; the guid is dropped, so any last component will do
		if _, err := r.useEffect(part + "/-"); err != nil {
			return fmt.Errorf("destruction effect %s: %w", part, err)
		}
	}
	// DetonationEffect partitions of the explosive props (explosiverust.go).
	for _, part := range []string{
		"fx/explostions/gasexplosions/fx_gasexplosion_m",
		"fx/explostions/gasexplosions/fx_gasexplosion_l_silo",
	} {
		if _, err := r.useEffect(part + "/-"); err != nil {
			return fmt.Errorf("prop detonation effect %s: %w", part, err)
		}
	}
	return nil
}
