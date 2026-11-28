package main

import (
	_ "audit_trail_service/routers"

	"audit_trail_service/internal/jsonoutput"
	"audit_trail_service/internal/observability"
	"context"
	"os"

	"github.com/beego/beego/v2/client/orm"
	beego "github.com/beego/beego/v2/server/web"
	_ "github.com/go-sql-driver/mysql"

	"github.com/beego/beego/v2/server/web/filter/cors"
)

func main() {
	code := run()
	jsonoutput.Close()
	if code != 0 {
		os.Exit(code)
	}
}

func run() int {
	observability.ConfigureFromConfig()
	observability.Install(beego.BeeApp)
	sqlConn, err := beego.AppConfig.String("sqlconn")
	if err != nil {
		observability.Logger(context.Background()).Error("database configuration unavailable", "outcome", "error")
		return 1
	}
	if beego.BConfig.RunMode == "dev" {
		beego.BConfig.WebConfig.DirectoryIndex = true
		beego.BConfig.WebConfig.StaticDir["/swagger"] = "swagger"
	}
	if err := orm.RegisterDataBase("default", "mysql", sqlConn); err != nil {
		observability.Logger(context.Background()).Error("database initialization failed", "outcome", "error")
		return 1
	}

	beego.InsertFilter("*", beego.BeforeRouter, cors.Allow(&cors.Options{
		AllowOrigins:     []string{"http://localhost:5173", "http://localhost:5174", "http://localhost:3000", "http://localhost:8000", "http://152.67.134.169", "http://13.40.60.131:8001", "http://185.249.227.127:9001", "http://185.249.227.127:9002", "http://167.86.115.44:8002", "http://5.252.55.191", "makufoodsltd.net", "https://makufoodsltd.net", "https://www.makufoodsltd.com", "https://makufoodsltd.com", "makufoodsltd.com", "https://admin.bridgeafrica.group", "https://mestechgh.com", "https://admin.mestechgh.com", "https://client.mestechgh.com", "https://authentication.mestechgh.com"},
		AllowMethods:     []string{"PUT", "PATCH", "POST", "GET", "DELETE"},
		AllowHeaders:     []string{"Origin", "Content-Type", "X-Requested-With"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
	}))
	beego.Run()
	return 0
}
