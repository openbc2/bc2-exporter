package main

// Ports of the earlier browser prototype data builders (Go-only plan step 4). Each port lives in its own files and registers its
// subcommand from there with `func init() { registerPort("name", runName) }`, so parallel ports never edit main.go;
// main.go's default branch looks the command up here.
var ports = map[string]func([]string) error{}

func registerPort(name string, run func([]string) error) {
	if _, dup := ports[name]; dup {
		panic("bc2export: port registered twice: " + name)
	}
	ports[name] = run
}
