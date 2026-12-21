package main

// Tables of the reload pack (port of scripts/build-reload-audio.js + build-weapon-audio.js): the wave rows the JS derivation
// (resolveLayers / weaponRows over the weapon rows, manifest foley ids and the dbx chain) produced, frozen (the wav columns are the source list; no size / sha256 pins). Source: the data/common/reload-audio/{manifest.json,PROVENANCE} the JS builders wrote (checked 2026-11-21).

// b3ReloadRowsText: pack id | wav (below sound/wav/) of the 1p view | wav of the 3p view or empty | patch over the defaults (key=value;...)
const b3ReloadRowsText = `
bu_smg_ump|Sound/Weapons/Handheld/BU_smg_UMP/BU_smg_UMP_Reload_Wave.wav||
ul_rif_fnscarl|Sound/Weapons/Handheld/UL_rif_FNSCARL/UL_rif_FNSCARL_reload_1p_Wave.wav|Sound/Weapons/Handheld/UL_rif_FNSCARL/UL_rif_FNSCARL_reload_3p_Wave.wav|maxInstances3p=4
mec_rif_9a91|Sound/Weapons/Handheld/MEC_rif_9A91/MEC_rif_9A91_Reload_1p_Wave.wav||
ul_shg_spas12|Sound/Weapons/Handheld/UL_shg_SPAS12/Spas-12_reload_1_1p_Wave.wav||
ul_shg_spas12_pump|Sound/Weapons/Handheld/UL_shg_SPAS12/Spas-12_Pump_1p_Wave.wav||
ul_shg_spas12_r2|Sound/Weapons/Handheld/UL_shg_SPAS12/Spas-12_reload_2_1p_Wave.wav||
ul_shg_spas12_r3|Sound/Weapons/Handheld/UL_shg_SPAS12/Spas-12_reload_3_1p_Wave.wav||
ul_shg_spas12_out|Sound/Weapons/Handheld/UL_shg_SPAS12/Spas-12_reload_out_1p_Wave.wav||
ul_shg_spas12_fire|Sound/Weapons/Handheld/UL_shg_SPAS12/UL_shg_SPAS12_Fire_Close_01_Wave.wav||slope=1;maxInstances=8
ul_shg_spas12_distant|Sound/Weapons/Distant_OneShots/Shotgun_Distant_01_Wave.wav||slope=0.6;maxInstances=6
us_sni_m24|Sound/Weapons/Handheld/US_sni_M24/US_sni_M24_Reload_1p_Wave.wav|Sound/Weapons/Handheld/US_sni_M24/US_sni_M24_Reload_3p_Wave.wav|
us_sni_m24_bolt|Sound/Weapons/Handheld/US_sni_M24/US_sni_M24_Bolt_Action_Wave.wav||
us_sni_m24_fire|Sound/Weapons/Handheld/US_sni_M24/US_sni_M24_fire_close_01_Wave.wav||slope=1;maxInstances=8
us_sni_m24_distant|Sound/Weapons/Distant_OneShots/Distant_OneShot_01_Wave.wav||slope=0.6;maxInstances=6
us_hg_m9beretta|Sound/Weapons/Handheld/RU_hg_MP443Grach/RU_hg_MP443Grach_reload_1p_3p_Wave.wav||
bu_lmg_mg36|Sound/Weapons/Handheld/BU_lmg_MG36/BU_lmg_MG36_Reload_1p_Wave.wav|Sound/Weapons/Handheld/BU_lmg_MG36/BU_lmg_MG36_Reload_3p_Wave.wav|
ru_sni_sv98|Sound/Weapons/Handheld/RU_sni_SV98/RU_sni_SV98_Reload_1p_Wave.wav||
ru_sni_sv98_bolt|Sound/Weapons/Handheld/RU_sni_SV98/RU_sni_SV98_Bolt_Action_Wave.wav||
ru_sni_sv98_fire|Sound/Weapons/Handheld/RU_sni_SV98/RU_sni_SV98_Fire_Close_Wave.wav||slope=1;maxInstances=8
ru_sni_sv98_distant|Sound/Weapons/Distant_OneShots/Distant_OneShot_01_Wave.wav||slope=0.6;maxInstances=6
ru_at_rpg7|Sound/Weapons/Handheld/RU_at_RPG7/RPG-7_reload_1p_Wave.wav|Sound/Weapons/Handheld/RU_at_RPG7/RPG-7_reload_3p_Wave.wav|
ru_at_rpg7_fire|Sound/Weapons/Handheld/RU_at_RPG7/RPG-7_fire_close_1_Wave.wav||slope=1;maxInstances=8
ru_at_rpg7_distant|Sound/Weapons/Handheld/US_at_M136/AntiTank_Fire_Distant_01_Wave.wav||slope=0.6;maxInstances=6
bu_lmg_mg3|Sound/Weapons/Handheld/BU_lmg_MG3/BU_lmg_MG3_reload_1p_Wave.wav|Sound/Weapons/Handheld/BU_lmg_MG3/BU_lmg_MG3_reload_3p_Wave.wav|
bu_smg_pp2000|Sound/Weapons/Handheld/BU_smg_PP2000/BU_smg_PP2000_Reload_Wave.wav||
mec_hg_mp412rex|Sound/Weapons/Handheld/MEC_hg_RexMP412/MEC_hg_RexMP412_Reload_1p_Wave.wav|Sound/Weapons/Handheld/MEC_hg_RexMP412/MEC_hg_RexMP412_Reload_3p_Wave.wav|
ru_rgl_aek971|Sound/Weapons/Handheld/RU_rif_AEK971/RU_rif_AEK-971_reload_1p_Wave.wav|Sound/Weapons/Handheld/RU_rif_AEK971/RU_rif_AEK-971_reload_3p_Wave.wav|
us_rif_xm8c|Sound/Weapons/Handheld/US_rif_XM8/US_rif_XM8_reload_1p_Wave.wav|Sound/Weapons/Handheld/US_rif_XM8/US_rif_XM8_reload_3p_Wave.wav|
us_rif_xm8lmg|Sound/Weapons/Handheld/US_lmg_M8/US_lmg_M8_Reload_1p_Wave.wav|Sound/Weapons/Handheld/US_lmg_M8/US_lmg_M8_Reload_3p_Wave.wav|
us_rgl_xm8|Sound/Weapons/Handheld/US_rif_XM8/US_rif_XM8_reload_1p_Wave.wav|Sound/Weapons/Handheld/US_rif_XM8/US_rif_XM8_reload_3p_Wave.wav|
bu_rif_g3|Sound/Weapons/Handheld/BU_rif_G3/BU_rif_G3_Reload_1p_Wave.wav||
m1911a1|Sound/Beach_SFX/Weapons/US Colt 1911/BSFX_We_Colt1911_Reload_01_Wave.wav||
us_hg_m9-3|Sound/Weapons/Handheld/RU_hg_MP443Grach/RU_hg_MP443Grach_reload_1p_3p_Wave.wav||
thompson|Sound/Beach_SFX/Weapons/US Thompson/BSFX_We_Thompson_Reload_01_Wave.wav||
m1garand|Sound/Beach_SFX/Weapons/US M1 Garand/BSFX_We_M1Garand_1PReload_01_Wave.wav||
tracerdartgun|Sound/Weapons/Handheld/TracerDartGun/Tracer_Dart_Gun_Reload_1p_Wave.wav|Sound/Weapons/Handheld/TracerDartGun/Tracer_Dart_Gun_Reload_3p_Wave.wav|
bu_rif_f2000|Sound/Weapons/Handheld/BU_rif_F2000/BU_rif_F2000_Reload_1p_Wave.wav|Sound/Weapons/Handheld/BU_rif_F2000/BU_rif_F2000_Reload_3p_Wave.wav|
bu_rif_mk14ebr|Sound/Weapons/Handheld/US_M14/US_M14_Reload_1p_Wave.wav||
bu_smg_imiuzi|Sound/Weapons/Handheld/BU_smg_IMIUZI/BU_smg_IMIUZI_Reload_1p_Wave.wav||
mec_rgl_steyraug|Sound/Weapons/Handheld/MEC_rif_SteyrAUG/MEC_rif_SteyrAUG_reload_1p_Wave.wav|Sound/Weapons/Handheld/MEC_rif_SteyrAUG/MEC_rif_SteyrAUG_reload_3p_Wave.wav|
ul_lmg_fnminimi|Sound/Weapons/Handheld/UL_lmg_FNMinimi/UL_lmg_FNMinimi_Reload_1p_Wave.wav|Sound/Weapons/Handheld/UL_lmg_FNMinimi/UL_lmg_FNminimi_Reload_3p_Wave.wav|
bu_sni_qby88|Sound/Weapons/Handheld/BU_sni_QBY-88/BU_sni_QBY-88_Reload_1p_Wave.wav|Sound/Weapons/Handheld/BU_sni_QBY-88/BU_sni_QBY-88_Reload_3p_Wave.wav|
mec_sni_gol|Sound/Weapons/Handheld/MEC_sni_GOL/MEC_sni_GOL_reload_1p_Wave.wav|Sound/Weapons/Handheld/MEC_sni_GOL/MEC_sni_GOL_reload_3p_Wave.wav|
mec_sni_gol_bolt|Sound/Weapons/Handheld/MEC_sni_GOL/MEC_sni_GOL_bolt_action_1p_Wave.wav||
mec_sni_gol_fire|Sound/Weapons/Handheld/MEC_sni_GOL/MEC_sni_GOL_Fire_Close_01_Wave.wav||slope=1;maxInstances=8
mec_sni_gol_distant|Sound/Weapons/Handheld/MEC_sni_GOL/MEC_sni_GOL_Fire_Distant_01_Wave.wav||slope=0.6;maxInstances=6
ul_sni_svu|Sound/Weapons/Handheld/UL_sni_SVU/UL_sni_SVU_Reload_1p_Wave.wav|Sound/Weapons/Handheld/UL_sni_SVU/UL_sni_SVU_Reload_3p_Wave.wav|
bu_rif_an94abakan|Sound/Weapons/Handheld/RU_rif_AEK971/RU_rif_AEK-971_reload_1p_Wave.wav|Sound/Weapons/Handheld/RU_rif_AEK971/RU_rif_AEK-971_reload_3p_Wave.wav|
bu_rif_m16a2|Sound/Weapons/Handheld/BU_rif_M16A2/BU_rif_M16A2_reload_1p_Wave.wav|Sound/Weapons/Handheld/BU_rif_M16A2/BU_rif_M16A2_reload_3p_Wave.wav|
ru_shg_saiga12|Sound/Weapons/Handheld/RU_shg_Saiga12/RU_shg_Saiga12_reload_1p_Wave.wav||
bu_sni_vssvintores|Sound/Weapons/Handheld/BU_sni_VSSVintores/BU_sni_VSSVintores_reload_1p_Wave.wav|Sound/Weapons/Handheld/BU_sni_VSSVintores/BU_sni_VSSVintores_reload_3p_Wave.wav|
mec_lmg_qjy88|Sound/Weapons/Handheld/MEC_lmg_QJY88/MEC_lmg_QJY88_Reload_1p_Wave.wav||
bu_sni_m95|Sound/Weapons/Handheld/BU_sni_M95/BU_sni_M95_reload_1p_Wave.wav|Sound/Weapons/Handheld/BU_sni_M95/BU_sni_M95_reload_3p_Wave.wav|
bu_sni_m95_bolt|Sound/Weapons/Handheld/BU_sni_M95/BU_sni_M95_bolt_action_3p_Wave.wav||
bu_sni_m95_fire|Sound/Weapons/Handheld/BU_sni_M95/BU_sni_M95_Fire_Close_Wave.wav||slope=1;maxInstances=8
bu_sni_m95_distant|Sound/Weapons/Distant_OneShots/Distant_OneShot_01_Wave.wav||slope=0.6;maxInstances=6
bu_shg_usas-12|Sound/Weapons/Handheld/BU_shg_USAS12/BU_shg_USAS12_Reload_1p_Wave.wav|Sound/Weapons/Handheld/BU_shg_USAS12/BU_shg_USAS12_Reload_3p_Wave.wav|
us_shg_remington870mcs|Sound/Weapons/Handheld/UL_shg_SPAS12/Spas-12_reload_1_1p_Wave.wav||
us_shg_remington870mcs_out|Sound/Weapons/Handheld/US_shg_Remington870MCS/US_shg_Remington870MCS_reload_out_1p_Wave.wav||
us_shg_remington870mcs_fire|Sound/Weapons/Handheld/US_shg_Remington870MCS/US_shg_Remington_Fire_Close_01_Wave.wav||slope=1;maxInstances=8
us_shg_remington870mcs_distant|Sound/Weapons/Distant_OneShots/Shotgun_Distant_01_Wave.wav||slope=0.6;maxInstances=6
bu_shg_neostead|Sound/Weapons/Handheld/BU_shg_Neostead/BU_shg_Neostead_Reload_1p_01_Wave.wav|Sound/Weapons/Handheld/BU_shg_Neostead/BU_shg_Neostead_Reload_3p_Wave.wav|
bu_shg_neostead_out|Sound/Weapons/Handheld/BU_shg_Neostead/BU_shg_Neostead_Reload_Out_1p_Wave.wav||
bu_shg_neostead_fire|Sound/Weapons/Handheld/BU_shg_Neostead/BU_shg_Neostead_fire_close_Wave.wav||slope=1;maxInstances=8
bu_shg_neostead_distant|Sound/Weapons/Distant_OneShots/Shotgun_Distant_01_Wave.wav||slope=0.6;maxInstances=6
mec_at_carlgustaf|Sound/Weapons/Handheld/MEC_at_CarlGustaf/MEC_at_CarlGustaf_Reload_1p_Wave.wav|Sound/Weapons/Handheld/MEC_at_CarlGustaf/MEC_at_CarlGustaf_Reload_3p_Wave.wav|
mec_at_carlgustaf_fire|Sound/Weapons/Handheld/MEC_at_CarlGustaf/MEC_at_CarlGustaf_Fire_Close_Wave.wav||slope=1;maxInstances=8
mec_at_carlgustaf_distant|Sound/Weapons/Handheld/US_at_M136/AntiTank_Fire_Distant_01_Wave.wav||slope=0.6;maxInstances=6
us_at_m136|Sound/Weapons/Handheld/US_at_M136/US_at_M136_Reload_1p_Wave.wav|Sound/Weapons/Handheld/US_at_M136/US_at_M136_Reload_3p_Wave.wav|
us_at_m136_fire|Sound/Weapons/Handheld/US_at_M136/US_at_M136_Fire_Close_Wave.wav||slope=1;maxInstances=8
us_at_m136_distant|Sound/Weapons/Handheld/US_at_M136/AntiTank_Fire_Distant_01_Wave.wav||slope=0.6;maxInstances=6
hud_ammo_pickup|Sound/UI/pickup_ammo_wave.wav||
`
