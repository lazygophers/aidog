package clientusage

import "github.com/lazygophers/aidog/internal/fsevents"

// FSEvents watches by path, as in Rust: a removed root keeps its stream.
const rewatchRemoved = false

// watchRoot watches dir and all below it.
func watchRoot(dir string) (func(), error) { return fsevents.Watch(dir, noteEvent) }
