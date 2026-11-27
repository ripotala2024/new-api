package main
import("embed";"io/fs")
//go:embed all:static
var embedded embed.FS
func portalAssets()fs.FS { f,e:=fs.Sub(embedded,"static");if e!=nil{panic(e)};return f }
