package main

import (
	"log"
	"os"
	"runtime"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"scomm_viva/internal/console"
	"scomm_viva/internal/view"
)

func main() {
	runtime.LockOSThread()
	path, err := console.ConfigPath()
	if override := os.Getenv("SCOMM_CONFIG"); override != "" {
		path, err = override, nil
	}
	settings := console.Defaults()
	var notice string
	if err == nil {
		settings, err = console.Load(path)
	}
	if err != nil {
		notice = "读取配置失败: " + err.Error()
		path = ""
	}
	model := view.New(settings, path, notice)
	defer model.Close()
	if err := app.RunApplication(func(a *app.Application) error {
		_, err := a.OpenWindow(model.Config(), new(gfx.Canvas))
		return err
	}); err != nil {
		log.Fatal(err)
	}
}
