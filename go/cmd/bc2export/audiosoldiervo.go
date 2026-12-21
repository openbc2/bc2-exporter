package main

// The soldier-vo pack: data/common/soldier-vo/ (manifest.json, PROVENANCE.md, *.opus, flat). The multiplayer soldier "bark" lines of the
// original (VO triggers Sound/VO_triggers/MP/{US,RU}/VO_MP_*_Generic, dbx), for a later client bark director: reloading, man down,
// impact comment, suppressed, throw grenade, friendly fire, spotted (self / radio), nice shot, killed infantry, offer first aid / ammo,
// request medic / ammo; sides US and RU x classes assault / demolition / support / recon (the dbx rows as / en / me / re).
// Death screams are not here (combat-audio). Sources are unpinned: the dialog node names of the dbx are the stable key (table below,
// resolved from VO_triggers via VO_EN / VO_Common, dbx quirks kept: US en "suppressed" plays the as node, US me throwgrenade has no underscore).
// Waves: <folder>/<node>_NN_wave.wav; US vomp_us_* / voge_us_* in Sound/VO/EN/bc2_us/<cls>/{v (_s), r (_r)}, RU voge_ru_* / voai_ru_*
// in Sound/VO/Common/bc2_ru/<cls>/v, RU vomp_ruen_* in Sound/VO/EN/bc2_ru/<cls>/{v, r}. Every variant of a node is taken; an empty
// side x class x event fails the build.
// Manifest: { version: 1, voices: { US|RU: { class: { event: [file] } } }, channels: { US|RU: { class: { event: "talk+scream" } } },
// events: { event: { channel, talk?, chance, pauseS, eventPauseS } }, files: [{ name, bytes, sha256, source }] }.
// chance / pauseS = VOGroup Chance / PauseTime of the US Generic file, eventPauseS = VOEvent PauseTime (RU differences in PROVENANCE).

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"bc2export/internal/opusenc"
)

func init() {
	registerAudioPack(audioPack{name: "soldier-vo", dir: "common/soldier-vo", build: buildSoldierVoAudio})
}

// svRows: side, event, class (as/en/me/re), the dialog nodes played ("node/T|S|R": talk / scream / radio channel).
var svRows = [][4]string{
	{"RU", "friendlyFire", "as", "vomp_ruen_as_alert_friendly_fire_s/S"},
	{"RU", "friendlyFire", "en", "vomp_ruen_en_alert_friendly_fire_s/S"},
	{"RU", "friendlyFire", "me", "vomp_ruen_me_alert_friendly_fire_s/S"},
	{"RU", "friendlyFire", "re", "vomp_ruen_re_alert_friendly_fire_s/S"},
	{"RU", "impactComment", "as", "voge_ru_as_impact_comment_s/T"},
	{"RU", "impactComment", "en", "voge_ru_en_impact_comment_s/T"},
	{"RU", "impactComment", "me", "voge_ru_me_impact_comment_s/T"},
	{"RU", "impactComment", "re", "voge_ru_re_impact_comment_s/T"},
	{"RU", "killedInfantry", "as", "voge_ru_as_killed_soldier_s/S"},
	{"RU", "killedInfantry", "en", "voge_ru_en_killed_soldier_s/S"},
	{"RU", "killedInfantry", "me", "voge_ru_me_killed_soldier_s/S"},
	{"RU", "killedInfantry", "re", "voge_ru_re_killed_soldier_s/S"},
	{"RU", "manDown", "as", "voge_ru_as_man_down_s/S"},
	{"RU", "manDown", "en", "voge_ru_en_man_down_s/S"},
	{"RU", "manDown", "me", "voge_ru_me_man_down_s/S"},
	{"RU", "manDown", "re", "voge_ru_re_man_down_s/S"},
	{"RU", "niceShot", "as", "voge_ru_as_niceshot_s/T voge_ru_as_niceshot_s/S"},
	{"RU", "niceShot", "en", "voge_ru_en_niceshot_s/T voge_ru_en_niceshot_s/S"},
	{"RU", "niceShot", "me", "voge_ru_me_niceshot_s/T voge_ru_me_niceshot_s/S"},
	{"RU", "niceShot", "re", "voge_ru_re_niceshot_s/T voge_ru_re_niceshot_s/S"},
	{"RU", "offerAmmo", "as", "vomp_ruen_as_throw_ammo_s/T vomp_ruen_as_throw_ammo_s/S"},
	{"RU", "offerAmmo", "en", "vomp_ruen_en_throw_ammo_s/T vomp_ruen_en_throw_ammo_s/S"},
	{"RU", "offerAmmo", "me", "vomp_ruen_me_throw_ammo_s/T vomp_ruen_me_throw_ammo_s/S"},
	{"RU", "offerAmmo", "re", "vomp_ruen_re_throw_ammo_s/T vomp_ruen_re_throw_ammo_s/S"},
	{"RU", "offerFirstAid", "as", "vomp_ruen_as_throw_first_aid_s/S"},
	{"RU", "offerFirstAid", "en", "vomp_ruen_en_throw_first_aid_s/S"},
	{"RU", "offerFirstAid", "me", "vomp_ruen_me_throw_first_aid_s/S"},
	{"RU", "offerFirstAid", "re", "vomp_ruen_re_throw_first_aid_s/S"},
	{"RU", "reloading", "as", "voge_ru_as_reloading_s/T voge_ru_as_reloading_s/S"},
	{"RU", "reloading", "en", "voge_ru_en_reloading_s/T voge_ru_en_reloading_s/S"},
	{"RU", "reloading", "me", "voge_ru_me_reloading_s/T voge_ru_me_reloading_s/S"},
	{"RU", "reloading", "re", "voge_ru_re_reloading_s/T"},
	{"RU", "requestAmmo", "as", "vomp_ruen_as_order_ammo_request_s/S"},
	{"RU", "requestAmmo", "en", "vomp_ruen_en_order_ammo_request_s/S"},
	{"RU", "requestAmmo", "me", "vomp_ruen_me_order_ammo_request_s/S"},
	{"RU", "requestAmmo", "re", "vomp_ruen_re_order_ammo_request_s/S"},
	{"RU", "requestMedic", "as", "vomp_ruen_as_order_first_aid_request_s/S"},
	{"RU", "requestMedic", "en", "vomp_ruen_en_order_first_aid_request_s/S"},
	{"RU", "requestMedic", "me", "vomp_ruen_me_order_first_aid_request_s/S"},
	{"RU", "requestMedic", "re", "vomp_ruen_re_order_first_aid_request_s/S"},
	{"RU", "spotRadio", "as", "vomp_ruen_as_spot_infantry_r/R"},
	{"RU", "spotRadio", "en", "vomp_ruen_en_spot_infantry_r/R"},
	{"RU", "spotRadio", "me", "vomp_ruen_me_spot_infantry_r/R"},
	{"RU", "spotRadio", "re", "vomp_ruen_re_spot_infantry_r/R"},
	{"RU", "spotSelf", "as", "vomp_ruen_as_spot_infantry_s/R"},
	{"RU", "spotSelf", "en", "vomp_ruen_en_spot_infantry_s/R"},
	{"RU", "spotSelf", "me", "vomp_ruen_me_spot_infantry_s/R"},
	{"RU", "spotSelf", "re", "vomp_ruen_re_spot_infantry_s/R"},
	{"RU", "suppressed", "as", "voai_ru_as_suppressed_s/S"},
	{"RU", "suppressed", "en", "voai_ru_en_suppressed_s/S"},
	{"RU", "suppressed", "me", "voai_ru_me_suppressed_s/S"},
	{"RU", "suppressed", "re", "voai_ru_re_suppressed_s/S"},
	{"RU", "throwGrenade", "as", "voge_ru_as_throwgrenade_s/S"},
	{"RU", "throwGrenade", "en", "voge_ru_en_throwgrenade_s/S"},
	{"RU", "throwGrenade", "me", "voge_ru_me_throwgrenade_s/S"},
	{"RU", "throwGrenade", "re", "voge_ru_re_throwgrenade_s/S"},
	{"US", "friendlyFire", "as", "vomp_us_as_alert_friendly_fire_s/S"},
	{"US", "friendlyFire", "en", "vomp_us_en_alert_friendly_fire_s/S"},
	{"US", "friendlyFire", "me", "vomp_us_me_alert_friendly_fire_s/S"},
	{"US", "friendlyFire", "re", "vomp_us_re_alert_friendly_fire_s/S"},
	{"US", "impactComment", "as", "voge_us_as_impact_comment_s/T voge_us_as_impact_comment_s/S"},
	{"US", "impactComment", "en", "voge_us_en_impact_comment_s/T voge_us_en_impact_comment_s/S"},
	{"US", "impactComment", "me", "voge_us_me_impact_comment_s/T voge_us_me_impact_comment_s/S"},
	{"US", "impactComment", "re", "voge_us_re_impact_comment_s/T voge_us_re_impact_comment_s/S"},
	{"US", "killedInfantry", "as", "voge_us_as_killed_soldier_s/S"},
	{"US", "killedInfantry", "en", "voge_us_en_killed_soldier_s/S"},
	{"US", "killedInfantry", "me", "voge_us_me_killed_soldier_s/S"},
	{"US", "killedInfantry", "re", "voge_us_re_killed_soldier_s/S"},
	{"US", "manDown", "as", "voge_us_as_man_down_s/S"},
	{"US", "manDown", "en", "voge_us_en_man_down_s/S"},
	{"US", "manDown", "me", "voge_us_me_man_down_s/S"},
	{"US", "manDown", "re", "voge_us_re_man_down_s/S"},
	{"US", "niceShot", "as", "voge_us_as_niceshot_s/S"},
	{"US", "niceShot", "en", "voge_us_en_niceshot_s/S"},
	{"US", "niceShot", "me", "voge_us_me_niceshot_s/S"},
	{"US", "niceShot", "re", "voge_us_re_niceshot_s/S"},
	{"US", "offerAmmo", "as", "vomp_us_as_throw_ammo_s/S"},
	{"US", "offerAmmo", "en", "vomp_us_en_throw_ammo_s/S"},
	{"US", "offerAmmo", "me", "vomp_us_me_throw_ammo_s/S"},
	{"US", "offerAmmo", "re", "vomp_us_re_throw_ammo_s/S"},
	{"US", "offerFirstAid", "as", "vomp_us_as_throw_first_aid_s/S"},
	{"US", "offerFirstAid", "en", "vomp_us_en_throw_first_aid_s/S"},
	{"US", "offerFirstAid", "me", "vomp_us_me_throw_first_aid_s/S"},
	{"US", "offerFirstAid", "re", "vomp_us_re_throw_first_aid_s/S"},
	{"US", "reloading", "as", "voge_us_as_reloading_s/T voge_us_as_reloading_s/S"},
	{"US", "reloading", "en", "voge_us_en_reloading_s/S"},
	{"US", "reloading", "me", "voge_us_me_reloading_s/T voge_us_me_reloading_s/S"},
	{"US", "reloading", "re", "voge_us_re_reloading_s/S"},
	{"US", "requestAmmo", "as", "vomp_us_as_order_ammo_request_s/S"},
	{"US", "requestAmmo", "en", "vomp_us_en_order_ammo_request_s/S"},
	{"US", "requestAmmo", "me", "vomp_us_me_order_ammo_request_s/S"},
	{"US", "requestAmmo", "re", "vomp_us_re_order_ammo_request_s/S"},
	{"US", "requestMedic", "as", "vomp_us_as_order_first_aid_request_s/S"},
	{"US", "requestMedic", "en", "vomp_us_en_order_first_aid_request_s/S"},
	{"US", "requestMedic", "me", "vomp_us_me_order_first_aid_request_s/S"},
	{"US", "requestMedic", "re", "vomp_us_re_order_first_aid_request_s/S"},
	{"US", "spotRadio", "as", "vomp_us_as_spot_infantry_r/R"},
	{"US", "spotRadio", "en", "vomp_us_en_spot_infantry_r/R"},
	{"US", "spotRadio", "me", "vomp_us_me_spot_infantry_r/R"},
	{"US", "spotRadio", "re", "vomp_us_re_spot_infantry_r/R"},
	{"US", "spotSelf", "as", "vomp_us_as_spot_infantry_s/R"},
	{"US", "spotSelf", "en", "vomp_us_en_spot_infantry_s/R"},
	{"US", "spotSelf", "me", "vomp_us_me_spot_infantry_s/R"},
	{"US", "spotSelf", "re", "vomp_us_re_spot_infantry_s/R"},
	{"US", "suppressed", "as", "voge_us_as_suppressed_s/S"},
	{"US", "suppressed", "en", "voge_us_as_suppressed_s/S"},
	{"US", "suppressed", "me", "voge_us_me_suppressed_s/S"},
	{"US", "suppressed", "re", "voge_us_re_suppressed_s/S"},
	{"US", "throwGrenade", "as", "voge_us_as_throw_grenade_s/S"},
	{"US", "throwGrenade", "en", "voge_us_en_throw_grenade_s/S"},
	{"US", "throwGrenade", "me", "voge_us_me_throwgrenade_s/S"},
	{"US", "throwGrenade", "re", "voge_us_re_throw_grenade_s/S"},
	{"US", "spotSniperSelf", "as", "vomp_us_as_spot_sniper_s/R"},
	{"US", "spotSniperSelf", "en", "vomp_us_en_spot_sniper_s/R"},
	{"US", "spotSniperSelf", "me", "vomp_us_me_spot_sniper_s/R"},
	{"US", "spotSniperSelf", "re", "vomp_us_re_spot_sniper_s/R"},
	{"RU", "spotSniperSelf", "as", "vomp_ruen_as_spot_sniper_s/R"},
	{"RU", "spotSniperSelf", "en", "vomp_ruen_en_spot_sniper_s/R"},
	{"RU", "spotSniperSelf", "me", "vomp_ruen_me_spot_sniper_s/R"},
	{"RU", "spotSniperSelf", "re", "vomp_ruen_re_spot_sniper_s/R"},
	{"US", "spotSniperRadio", "as", "vomp_us_as_spot_sniper_r/R"},
	{"US", "spotSniperRadio", "en", "vomp_us_en_spot_sniper_r/R"},
	{"US", "spotSniperRadio", "me", "vomp_us_me_spot_sniper_r/R"},
	{"US", "spotSniperRadio", "re", "vomp_us_re_spot_sniper_r/R"},
	{"RU", "spotSniperRadio", "as", "vomp_ruen_as_spot_sniper_r/R"},
	{"RU", "spotSniperRadio", "en", "vomp_ruen_en_spot_sniper_r/R"},
	{"RU", "spotSniperRadio", "me", "vomp_ruen_me_spot_sniper_r/R"},
	{"RU", "spotSniperRadio", "re", "vomp_ruen_re_spot_sniper_r/R"},
	{"US", "spotTankSelf", "as", "vomp_us_as_spot_tank_s/R"},
	{"US", "spotTankSelf", "en", "vomp_us_en_spot_tank_s/R"},
	{"US", "spotTankSelf", "me", "vomp_us_me_spot_tank_s/R"},
	{"US", "spotTankSelf", "re", "vomp_us_re_spot_tank_s/R"},
	{"RU", "spotTankSelf", "as", "vomp_ruen_as_spot_tank_s/R"},
	{"RU", "spotTankSelf", "en", "vomp_ruen_en_spot_tank_s/R"},
	{"RU", "spotTankSelf", "me", "vomp_ruen_me_spot_tank_s/R"},
	{"RU", "spotTankSelf", "re", "vomp_ruen_re_spot_tank_s/R"},
	{"US", "spotTankRadio", "as", "vomp_us_as_spot_tank_r/R"},
	{"US", "spotTankRadio", "en", "vomp_us_en_spot_tank_r/R"},
	{"US", "spotTankRadio", "me", "vomp_us_me_spot_tank_r/R"},
	{"US", "spotTankRadio", "re", "vomp_us_re_spot_tank_r/R"},
	{"RU", "spotTankRadio", "as", "vomp_ruen_as_spot_tank_r/R"},
	{"RU", "spotTankRadio", "en", "vomp_ruen_en_spot_tank_r/R"},
	{"RU", "spotTankRadio", "me", "vomp_ruen_me_spot_tank_r/R"},
	{"RU", "spotTankRadio", "re", "vomp_ruen_re_spot_tank_r/R"},
	{"US", "spotLightTankSelf", "as", "vomp_us_as_spot_light_tank_s/R"},
	{"US", "spotLightTankSelf", "en", "vomp_us_en_spot_light_tank_s/R"},
	{"US", "spotLightTankSelf", "me", "vomp_us_me_spot_light_tank_s/R"},
	{"US", "spotLightTankSelf", "re", "vomp_us_re_spot_light_tank_s/R"},
	{"RU", "spotLightTankSelf", "as", "vomp_ruen_as_spot_light_tank_s/R"},
	{"RU", "spotLightTankSelf", "en", "vomp_ruen_en_spot_light_tank_s/R"},
	{"RU", "spotLightTankSelf", "me", "vomp_ruen_me_spot_light_tank_s/R"},
	{"RU", "spotLightTankSelf", "re", "vomp_ruen_re_spot_light_tank_s/R"},
	{"US", "spotLightTankRadio", "as", "vomp_us_as_spot_light_tank_r/R"},
	{"US", "spotLightTankRadio", "en", "vomp_us_en_spot_light_tank_r/R"},
	{"US", "spotLightTankRadio", "me", "vomp_us_me_spot_light_tank_r/R"},
	{"US", "spotLightTankRadio", "re", "vomp_us_re_spot_light_tank_r/R"},
	{"RU", "spotLightTankRadio", "as", "vomp_ruen_as_spot_light_tank_r/R"},
	{"RU", "spotLightTankRadio", "en", "vomp_ruen_en_spot_light_tank_r/R"},
	{"RU", "spotLightTankRadio", "me", "vomp_ruen_me_spot_light_tank_r/R"},
	{"RU", "spotLightTankRadio", "re", "vomp_ruen_re_spot_light_tank_r/R"},
	{"US", "spotVehicleSelf", "as", "vomp_us_as_spot_vehicle_s/R"},
	{"US", "spotVehicleSelf", "en", "vomp_us_en_spot_vehicle_s/R"},
	{"US", "spotVehicleSelf", "me", "vomp_us_me_spot_vehicle_s/R"},
	{"US", "spotVehicleSelf", "re", "vomp_us_re_spot_vehicle_s/R"},
	{"RU", "spotVehicleSelf", "as", "vomp_ruen_as_spot_vehicle_s/R"},
	{"RU", "spotVehicleSelf", "en", "vomp_ruen_en_spot_vehicle_s/R"},
	{"RU", "spotVehicleSelf", "me", "vomp_ruen_me_spot_vehicle_s/R"},
	{"RU", "spotVehicleSelf", "re", "vomp_ruen_re_spot_vehicle_s/R"},
	{"US", "spotVehicleRadio", "as", "vomp_us_as_spot_vehicle_r/R"},
	{"US", "spotVehicleRadio", "en", "vomp_us_en_spot_vehicle_r/R"},
	{"US", "spotVehicleRadio", "me", "vomp_us_me_spot_vehicle_r/R"},
	{"US", "spotVehicleRadio", "re", "vomp_us_re_spot_vehicle_r/R"},
	{"RU", "spotVehicleRadio", "as", "vomp_ruen_as_spot_vehicle_r/R"},
	{"RU", "spotVehicleRadio", "en", "vomp_ruen_en_spot_vehicle_r/R"},
	{"RU", "spotVehicleRadio", "me", "vomp_ruen_me_spot_vehicle_r/R"},
	{"RU", "spotVehicleRadio", "re", "vomp_ruen_re_spot_vehicle_r/R"},
	{"US", "spotHeloSelf", "as", "vomp_us_as_spot_helo_s/R"},
	{"US", "spotHeloSelf", "en", "vomp_us_en_spot_helo_s/R"},
	{"US", "spotHeloSelf", "me", "vomp_us_me_spot_helo_s/R"},
	{"US", "spotHeloSelf", "re", "vomp_us_re_spot_helo_s/R"},
	{"RU", "spotHeloSelf", "as", "vomp_ruen_as_spot_helo_s/R"},
	{"RU", "spotHeloSelf", "en", "vomp_ruen_en_spot_helo_s/R"},
	{"RU", "spotHeloSelf", "me", "vomp_ruen_me_spot_helo_s/R"},
	{"RU", "spotHeloSelf", "re", "vomp_ruen_re_spot_helo_s/R"},
	{"US", "spotHeloRadio", "as", "vomp_us_as_spot_helo_r/R"},
	{"US", "spotHeloRadio", "en", "vomp_us_en_spot_helo_r/R"},
	{"US", "spotHeloRadio", "me", "vomp_us_me_spot_helo_r/R"},
	{"US", "spotHeloRadio", "re", "vomp_us_re_spot_helo_r/R"},
	{"RU", "spotHeloRadio", "as", "vomp_ruen_as_spot_helo_r/R"},
	{"RU", "spotHeloRadio", "en", "vomp_ruen_en_spot_helo_r/R"},
	{"RU", "spotHeloRadio", "me", "vomp_ruen_me_spot_helo_r/R"},
	{"RU", "spotHeloRadio", "re", "vomp_ruen_re_spot_helo_r/R"},
	{"US", "spotPatrolBoatSelf", "as", "vomp_us_as_spot_pbl_s/R"},
	{"US", "spotPatrolBoatSelf", "en", "vomp_us_en_spot_pbl_s/R"},
	{"US", "spotPatrolBoatSelf", "me", "vomp_us_me_spot_pbl_s/R"},
	{"US", "spotPatrolBoatSelf", "re", "vomp_us_re_spot_pbl_s/R"},
	{"RU", "spotPatrolBoatSelf", "as", "vomp_ruen_as_spot_pbl_s/R"},
	{"RU", "spotPatrolBoatSelf", "en", "vomp_ruen_en_spot_pbl_s/R"},
	{"RU", "spotPatrolBoatSelf", "me", "vomp_ruen_me_spot_pbl_s/R"},
	{"RU", "spotPatrolBoatSelf", "re", "vomp_ruen_re_spot_pbl_s/R"},
	{"US", "spotPatrolBoatRadio", "as", "vomp_us_as_spot_pbl_r/R"},
	{"US", "spotPatrolBoatRadio", "en", "vomp_us_en_spot_pbl_r/R"},
	{"US", "spotPatrolBoatRadio", "me", "vomp_us_me_spot_pbl_r/R"},
	{"US", "spotPatrolBoatRadio", "re", "vomp_us_re_spot_pbl_r/R"},
	{"RU", "spotPatrolBoatRadio", "as", "vomp_ruen_as_spot_pbl_r/R"},
	{"RU", "spotPatrolBoatRadio", "en", "vomp_ruen_en_spot_pbl_r/R"},
	{"RU", "spotPatrolBoatRadio", "me", "vomp_ruen_me_spot_pbl_r/R"},
	{"RU", "spotPatrolBoatRadio", "re", "vomp_ruen_re_spot_pbl_r/R"},
	{"US", "spotPwcSelf", "as", "vomp_us_as_spot_pwc_s/R"},
	{"US", "spotPwcSelf", "en", "vomp_us_en_spot_pwc_s/R"},
	{"US", "spotPwcSelf", "me", "vomp_us_me_spot_pwc_s/R"},
	{"US", "spotPwcSelf", "re", "vomp_us_re_spot_pwc_s/R"},
	{"RU", "spotPwcSelf", "as", "vomp_ruen_as_spot_pwc_s/R"},
	{"RU", "spotPwcSelf", "en", "vomp_ruen_en_spot_pwc_s/R"},
	{"RU", "spotPwcSelf", "me", "vomp_ruen_me_spot_pwc_s/R"},
	{"RU", "spotPwcSelf", "re", "vomp_ruen_re_spot_pwc_s/R"},
	{"US", "spotPwcRadio", "as", "vomp_us_as_spot_pwc_r/R"},
	{"US", "spotPwcRadio", "en", "vomp_us_en_spot_pwc_r/R"},
	{"US", "spotPwcRadio", "me", "vomp_us_me_spot_pwc_r/R"},
	{"US", "spotPwcRadio", "re", "vomp_us_re_spot_pwc_r/R"},
	{"RU", "spotPwcRadio", "as", "vomp_ruen_as_spot_pwc_r/R"},
	{"RU", "spotPwcRadio", "en", "vomp_ruen_en_spot_pwc_r/R"},
	{"RU", "spotPwcRadio", "me", "vomp_ruen_me_spot_pwc_r/R"},
	{"RU", "spotPwcRadio", "re", "vomp_ruen_re_spot_pwc_r/R"},
	{"US", "spotUavSelf", "as", "vomp_us_as_spot_uav_s/R"},
	{"US", "spotUavSelf", "en", "vomp_us_en_spot_uav_s/R"},
	{"US", "spotUavSelf", "me", "vomp_us_me_spot_uav_s/R"},
	{"US", "spotUavSelf", "re", "vomp_us_re_spot_uav_s/R"},
	{"RU", "spotUavSelf", "as", "vomp_ruen_as_spot_uav_s/R"},
	{"RU", "spotUavSelf", "en", "vomp_ruen_en_spot_uav_s/R"},
	{"RU", "spotUavSelf", "me", "vomp_ruen_me_spot_uav_s/R"},
	{"RU", "spotUavSelf", "re", "vomp_ruen_re_spot_uav_s/R"},
	{"US", "spotUavRadio", "as", "vomp_us_as_spot_uav_r/R"},
	{"US", "spotUavRadio", "en", "vomp_us_en_spot_uav_r/R"},
	{"US", "spotUavRadio", "me", "vomp_us_me_spot_uav_r/R"},
	{"US", "spotUavRadio", "re", "vomp_us_re_spot_uav_r/R"},
	{"RU", "spotUavRadio", "as", "vomp_ruen_as_spot_uav_r/R"},
	{"RU", "spotUavRadio", "en", "vomp_ruen_en_spot_uav_r/R"},
	{"RU", "spotUavRadio", "me", "vomp_ruen_me_spot_uav_r/R"},
	{"RU", "spotUavRadio", "re", "vomp_ruen_re_spot_uav_r/R"},
	{"US", "spotExplosivesSelf", "as", "vomp_us_as_spot_explosives_s/R"},
	{"US", "spotExplosivesSelf", "en", "vomp_us_en_spot_explosives_s/R"},
	{"US", "spotExplosivesSelf", "me", "vomp_us_me_spot_explosives_s/R"},
	{"US", "spotExplosivesSelf", "re", "vomp_us_re_spot_explosives_s/R"},
	{"RU", "spotExplosivesSelf", "as", "vomp_ruen_as_spot_explosives_s/R"},
	{"RU", "spotExplosivesSelf", "en", "vomp_ruen_en_spot_explosives_s/R"},
	{"RU", "spotExplosivesSelf", "me", "vomp_ruen_me_spot_explosives_s/R"},
	{"RU", "spotExplosivesSelf", "re", "vomp_ruen_re_spot_explosives_s/R"},
	{"US", "spotExplosivesRadio", "as", "vomp_us_as_spot_explosives_r/R"},
	{"US", "spotExplosivesRadio", "en", "vomp_us_en_spot_explosives_r/R"},
	{"US", "spotExplosivesRadio", "me", "vomp_us_me_spot_explosives_r/R"},
	{"US", "spotExplosivesRadio", "re", "vomp_us_re_spot_explosives_r/R"},
	{"RU", "spotExplosivesRadio", "as", "vomp_ruen_as_spot_explosives_r/R"},
	{"RU", "spotExplosivesRadio", "en", "vomp_ruen_en_spot_explosives_r/R"},
	{"RU", "spotExplosivesRadio", "me", "vomp_ruen_me_spot_explosives_r/R"},
	{"RU", "spotExplosivesRadio", "re", "vomp_ruen_re_spot_explosives_r/R"},
	{"US", "spotMineSelf", "as", "vomp_us_as_spot_mine_s/R"},
	{"US", "spotMineSelf", "en", "vomp_us_en_spot_mine_s/R"},
	{"US", "spotMineSelf", "me", "vomp_us_me_spot_mine_s/R"},
	{"US", "spotMineSelf", "re", "vomp_us_re_spot_mine_s/R"},
	{"RU", "spotMineSelf", "as", "vomp_ruen_as_spot_mine_s/R"},
	{"RU", "spotMineSelf", "en", "vomp_ruen_en_spot_mine_s/R"},
	{"RU", "spotMineSelf", "me", "vomp_ruen_me_spot_mine_s/R"},
	{"RU", "spotMineSelf", "re", "vomp_ruen_re_spot_mine_s/R"},
	{"US", "spotMineRadio", "as", "vomp_us_as_spot_mine_r/R"},
	{"US", "spotMineRadio", "en", "vomp_us_en_spot_mine_r/R"},
	{"US", "spotMineRadio", "me", "vomp_us_me_spot_mine_r/R"},
	{"US", "spotMineRadio", "re", "vomp_us_re_spot_mine_r/R"},
	{"RU", "spotMineRadio", "as", "vomp_ruen_as_spot_mine_r/R"},
	{"RU", "spotMineRadio", "en", "vomp_ruen_en_spot_mine_r/R"},
	{"RU", "spotMineRadio", "me", "vomp_ruen_me_spot_mine_r/R"},
	{"RU", "spotMineRadio", "re", "vomp_ruen_re_spot_mine_r/R"},
}

// svBitrate: this pack only (radio / bark voice, mono sources): Opus VBR, application voip, 24k (the global audioEnc is 96k).
const svBitrate = 24000

const svEnc = "libopus 1.6.1 (bc2export, opus-go) voip 24k VBR, mono"

var svClasses = [][2]string{{"assault", "as"}, {"demolition", "en"}, {"support", "me"}, {"recon", "re"}}

type svEvent struct {
	key                        string
	chance, pauseS, eventPause float64
	ruNote                     string
}

// the dbx values (US Generic; the RU file differs where ruNote says so)
var svEvents = []svEvent{
	{"reloading", 30, 30, 0, ""},
	{"manDown", 100, 15, 0, ""},
	{"impactComment", 50.069, 21.862, 0, "RU chance 50.347"},
	{"suppressed", 60.749, 10, 0, ""},
	{"throwGrenade", 100, 10, 0, ""},
	{"friendlyFire", 100, 0, 10.097, "RU eventPauseS 3"},
	{"spotSelf", 100, 1, 0, "RU pauseS 0"},
	{"spotRadio", 100, 1, 0, "RU pauseS 0"},
	{"niceShot", 100, 0, 20, ""},
	{"killedInfantry", 100, 0, 0, "RU eventPauseS 20"},
	{"offerFirstAid", 100, 3, 0, "RU pauseS 0"},
	{"offerAmmo", 100, 0, 0, ""},
	{"requestMedic", 100, 0, 0, ""},
	{"requestAmmo", 100, 0, 0, ""},
	{"spotSniperSelf", 100, 0, 0, ""},
	{"spotSniperRadio", 100, 0, 0, ""},
	{"spotTankSelf", 100, 0, 0, ""},
	{"spotTankRadio", 100, 0, 0, ""},
	{"spotLightTankSelf", 100, 0, 0, ""},
	{"spotLightTankRadio", 100, 0, 0, ""},
	{"spotVehicleSelf", 100, 0, 0, ""},
	{"spotVehicleRadio", 100, 0, 0, ""},
	{"spotHeloSelf", 100, 0, 0, ""},
	{"spotHeloRadio", 100, 0, 0, ""},
	{"spotPatrolBoatSelf", 100, 0, 0, ""},
	{"spotPatrolBoatRadio", 100, 0, 0, ""},
	{"spotPwcSelf", 100, 0, 0, ""},
	{"spotPwcRadio", 100, 0, 0, ""},
	{"spotUavSelf", 100, 0, 0, ""},
	{"spotUavRadio", 100, 0, 0, ""},
	{"spotExplosivesSelf", 100, 0, 0, ""},
	{"spotExplosivesRadio", 100, 0, 0, ""},
	{"spotMineSelf", 100, 0, 0, ""},
	{"spotMineRadio", 100, 0, 0, ""},
}

var svNodeRe = regexp.MustCompile(`^(vomp_us|voge_us|voge_ru|voai_ru|vomp_ruen)_(as|en|me|re)_.*_([sr])$`)

// svDir is the archive folder (below sound/wav/) of a node ("_s" -> v, "_r" -> r).
func svDir(node string) (string, error) {
	m := svNodeRe.FindStringSubmatch(node)
	if m == nil {
		return "", fmt.Errorf("soldier-vo: unknown node %s", node)
	}
	sub := map[string]string{"s": "v", "r": "r"}[m[3]]
	switch m[1] {
	case "vomp_us", "voge_us":
		return "Sound/VO/EN/bc2_us/" + m[2] + "/" + sub, nil
	case "voge_ru", "voai_ru":
		if sub != "v" {
			return "", fmt.Errorf("soldier-vo: %s: radio node in the common RU folder", node)
		}
		return "Sound/VO/Common/bc2_ru/" + m[2] + "/v", nil
	}
	return "Sound/VO/EN/bc2_ru/" + m[2] + "/" + sub, nil
}

type svKey struct{ side, class, event string }

func buildSoldierVoAudio(a *audioCtx) ([]audioFile, error) {
	listed := map[string][]string{} // folder -> waves
	nodeWaves := func(node string) ([]string, error) {
		dir, err := svDir(node)
		if err != nil {
			return nil, err
		}
		if _, ok := listed[dir]; !ok {
			listed[dir] = b1ListWaves(a, dir)
		}
		re := regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(node) + `_[0-9]+`)
		var out []string
		for _, rel := range listed[dir] {
			if re.MatchString(baseOf(rel)) {
				out = append(out, rel)
			}
		}
		return out, nil
	}
	rels := map[svKey][]string{}
	chans := map[svKey]string{}
	evChans := map[string]map[byte]bool{}
	relSet := map[string]bool{}
	for _, r := range svRows {
		cls := ""
		for _, c := range svClasses {
			if c[1] == r[2] {
				cls = c[0]
			}
		}
		k := svKey{r[0], cls, r[1]}
		have := map[byte]bool{}
		for _, tok := range strings.Fields(r[3]) {
			node, ch, _ := strings.Cut(tok, "/")
			ws, err := nodeWaves(node)
			if err != nil {
				return nil, err
			}
			if len(ws) == 0 {
				d, _ := svDir(node)
				return nil, fmt.Errorf("soldier-vo: %s %s %s: node %s has no waves in %s", r[0], cls, r[1], node, d)
			}
			for _, w := range ws {
				relSet[w] = true
				dup := false
				for _, x := range rels[k] {
					dup = dup || x == w
				}
				if !dup {
					rels[k] = append(rels[k], w)
				}
			}
			have[ch[0]] = true
			if evChans[r[1]] == nil {
				evChans[r[1]] = map[byte]bool{}
			}
			evChans[r[1]][ch[0]] = true
		}
		var cs []string
		for _, c := range []byte("TSR") {
			if have[c] {
				cs = append(cs, map[byte]string{'T': "talk", 'S': "scream", 'R': "radio"}[c])
			}
		}
		chans[k] = strings.Join(cs, "+")
	}
	var all []string
	for w := range relSet {
		all = append(all, w)
	}
	sort.Strings(all)
	pins := make([]apin, len(all))
	for i, w := range all {
		pins[i] = apin{rel: w}
	}
	src, err := b1Prepare(a, pins, func(int) opusenc.Options { return opusenc.Options{Bitrate: svBitrate, Application: "voip"} }, false)
	if err != nil {
		return nil, err
	}
	dir := audioDir("soldier-vo")
	nameOf := map[string]string{}
	seen := map[string]string{}
	var files []audioFile
	var fl []any
	var rows []string
	total := 0
	for i, w := range all {
		name := opusOf(baseOf(w))
		if o, ok := seen[strings.ToLower(name)]; ok {
			return nil, fmt.Errorf("soldier-vo: duplicate basename %s (%s, %s)", name, o, w)
		}
		seen[strings.ToLower(name)] = w
		nameOf[w] = name
		op := src[i].opus
		files = append(files, audioFile{dir + "/" + name, op})
		source := "sound/wav/" + w
		fl = append(fl, om("name", name, "bytes", len(op), "sha256", sha256Hex(op), "source", source))
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s |", name, len(op), sha256Hex(op), source))
		total += len(op)
	}
	voices, channels := om(), om()
	var counts []string
	for _, side := range []string{"US", "RU"} {
		so, co := om(), om()
		for _, c := range svClasses {
			vo, cho := om(), om()
			for _, e := range svEvents {
				k := svKey{side, c[0], e.key}
				if len(rels[k]) == 0 {
					return nil, fmt.Errorf("soldier-vo: %s %s %s: no files", side, c[0], e.key)
				}
				var fs []any
				for _, w := range rels[k] {
					fs = append(fs, nameOf[w])
				}
				vo.set(e.key, fs)
				cho.set(e.key, chans[k])
				counts = append(counts, fmt.Sprintf("%s %s %s %d", side, c[0], e.key, len(fs)))
			}
			so.set(c[0], vo)
			co.set(c[0], cho)
		}
		voices.set(side, so)
		channels.set(side, co)
	}
	events := om()
	var evRows []string
	for _, e := range svEvents {
		c := evChans[e.key]
		ch := "talk"
		switch {
		case c['S']:
			ch = "scream"
		case c['R']:
			ch = "radio"
		}
		kv := []any{"channel", ch}
		if c['S'] && c['T'] {
			kv = append(kv, "talk", true)
		}
		kv = append(kv, "chance", e.chance, "pauseS", e.pauseS, "eventPauseS", e.eventPause)
		events.set(e.key, om(kv...))
		evRows = append(evRows, fmt.Sprintf("| %s | %s | %v | %v | %v | %s |", e.key, ch, e.chance, e.pauseS, e.eventPause, e.ruNote))
	}
	manifest := []byte(jsStringify(om("version", 1, "voices", voices, "channels", channels, "events", events, "files", fl), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# data/common/soldier-vo provenance

Derived (deterministic, no timestamps) data (soldier barks for a client bark director). `+audioProvRegen("soldier-vo")+`
Sources: the original MP voice lines (EALayer3 WAVs, decoded as the sound step does, unpinned: the dialog node names are the key), encoded to Opus in Ogg (`+svEnc+`, extension .opus; this pack only is below the 96k of the other packs because it is radio / bark voice; before: 632 files at 96k, 14,438,413 bytes on disk incl. manifest). Death screams are in combat-audio, not here.
Spot lines (all on the radio channel R): events spot<Kind>Self / spot<Kind>Radio for Kind = Sniper, Tank, LightTank (original kind light_tank = APC), Vehicle, Helo, PatrolBoat (pbl), Pwc, Uav, Explosives, Mine, next to the infantry spotSelf / spotRadio; nodes vomp_us_<cls>_spot_<kind>_<s|r> / vomp_ruen_<cls>_spot_<kind>_<s|r>. VOGroup Chance 100 and PauseTime 0 on every one of them (read from the dbx, US and RU; only US infantry has 1 s), VOEvent PauseTime 0. NOT exported: Spotted_Artillery (RU radio only, no such target in our game) and Enemy_Behind_Teammate (a separate server trigger, not planned); orphan waves quad / buggy / cutter have no VOEvent.
Nodes: resolved from the dbx Sound/VO_triggers/MP/{US,RU}/VO_MP_*_Generic events (VOLine dialog lines via VO_EN / VO_Common), per class row as / en / me / re = assault / demolition / support / recon; dbx quirks kept (US en "suppressed" plays voge_us_as_suppressed_s; US me throwgrenade is voge_us_me_throwgrenade_s). Every variant of a node is included.
Archive folders: US Sound/VO/EN/bc2_us/<cls>/{v,r}; RU voge_ru_* / voai_ru_* in Sound/VO/Common/bc2_ru/<cls>/v, RU vomp_ruen_* in Sound/VO/EN/bc2_ru/<cls>/{v,r}.
Chance / pause: read from the US Generic file (VOGroup Chance / PauseTime, VOEvent PauseTime) . Channel: scream when any line is a scream (plus talk:true when a talk line exists too), radio for the radio lines; the manifest "channels" gives the per side / class channel set.
Total `+fmt.Sprint(len(all))+` files, `+fmt.Sprint(total)+` bytes (excluding manifest.json and this file).

| event | channel | chance | pauseS | eventPauseS | RU differs |
|---|---|---|---|---|---|
`) + strings.Join(evRows, "\n") + "\n\nVariant counts (side class event count):\n\n" + strings.Join(counts, "\n") + bt("\n\n| file | bytes | sha256 | source |\n|---|---|---|---|\n") + strings.Join(rows, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}
