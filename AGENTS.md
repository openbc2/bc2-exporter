# bc2-exporter: agent rules

Exporter: your BC2 game folder -> the data sets the games read (set A `<out>`, set B `<out>/rust`), as one Go binary (`go/cmd/bc2export`); fewest steps, fast partial export for players, full export for us.
Rules: the OpenBC2 repo's AGENTS.md (code, evidence, git) and your own `AGENTS.local.md` (machine rules, git-ignored) when it exists.
Join data by game keys (shader db key, names), never by a hash of tool output.
