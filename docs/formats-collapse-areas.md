# `<map>/destruction/collapse-areas.json`

Writer: `go/cmd/bc2export/collapseareas.go` (`bc2export collapse-areas --map arica --out <root> [--in <root>] [--fe <export tree>]`).
Run it after `destruction-pack` (needs `<out>/<map>/destruction/{collapse.json,parts-index.json}`) and `collpack` (`<in>/<map>/collision-pack.bin`).
Test: `TestCollapseAreasCounts` (`collapseareas_test.go`).

Source: the level dbx `dbx/levels/<LEVEL>.dbx.json` (LevelData `EventConnections`; ReferenceObjectData, DamageAreaTriggerEntityData,
ClearAreaTriggerEntityData, AreaGeometryEntityData, AabbGeometryEntityData instances). Original behaviour: re:S0724 (kill volume),
re:S0726 (cadence), re:S0725 / re:S0757 (ClearArea). All coordinates are world space (metres, Y up), float32 values printed in their shortest form.

```
{ schema: 1, map, level, notes, totals: {"placements.<kind>", "damageArea.<kind>", "clearArea.<kind>", "external.<kind>": n},
  placements: [ {
    guid          placement guid (the ReferenceObjectData guid of the level, = guid of the pack instance)
    label         level.json label ("House_06_8x8_0007"), levelPlacement = index into level.json placements (-1 none)
    asset         collision pack asset path (a key of collapse.json assets), blueprint = the ReferencedObject (no guid)
    packInstance  index of the instance in collision-pack.bin (inst.records)
    worldPlacement  placement number of parts-index.json for the big buildings (house_07, ind_factory), else null
    position[3], matrix[16]   pack instance translation; Transform of the ReferenceObjectData (dbx order, translation at 12-14)
    connections: [ {
      sourceEvent   "onDestroyed" | "onAboutToBeDestroyed" | ...     targetEvent  "DamageArea" | "ClearArea" | "Start" | "Stop" | "Destroy" ...
      target        {guid, type, name?, ref? (ReferenceObjectData target: its referenced asset), position?, external? (target not in this level dbx: type "external", ref = "<partition>/<guid>")}
      damageArea?   {area, damagePerSecond, damageTime, delay, runOnce, enabled, damageSoldiers, damageVehicles, damageBangers}
      clearArea?    {area|null, areas[], action, delay, runOnce, enabled, removeSoldiers/Vehicles/Bangers/Effects/StaticModels,
                     excludeImmortalSoldiersInTeam, teamOfImmortalSoldiers, soldiersToExclude (count)}
    } ] } ] }
shape = {kind:"polygon", guid, name, height, nodes:[[x,y,z]...] (chain order from the node the Area names, via Next), closed}
      | {kind:"aabb", guid, name, matrix[16] (Transform: orientation rows + translation at 12-14), extents[3] (raw Extents; full or half length [U], S0725)}
```
Every connection of a collapsible placement is listed (guard towers too: their onDestroyed fires after allDown without isRuin, S0600), in dbx order.
Placements without any connection are listed with `connections: []`. The sampling of a DamageArea (10 updates 1/3 s apart, DamagePerSecond / 3 each) is
engine behaviour (S0726), not data; the file only carries DamageTime / Delay / RunOnce / Enabled.

Arica (mp_006cq): 24 placements (house_06 7, house_07 9, ind_factory 4, guardtower 4); DamageArea connections 7 / 8 / 4 / 4, ClearArea 7 / 8 / 2 / 4;
house 10000 dps 3 s, guard tower 200 dps 3 s. House_07 has one more DamageArea connection into another partition (`levels/mp_006/goldrush`): external.
