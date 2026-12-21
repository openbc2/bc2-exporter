package main

import "math"

// V8 computes Math.sin / Math.acos with fdlibm ports; Go's math package uses other algorithms (last-ulp differences are possible).
func a3Sin(x float64) float64  { return math.Sin(x) }
func a3Acos(x float64) float64 { return math.Acos(x) }
