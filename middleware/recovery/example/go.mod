module example-recovery

go 1.26.0

require (
	rivaas.dev/middleware/recovery v0.0.0
	rivaas.dev/router v0.15.0
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/kr/text v0.2.0 // indirect
	go.opentelemetry.io/otel v1.47.0 // indirect
	go.opentelemetry.io/otel/trace v1.47.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/term v0.48.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace (
	rivaas.dev/binding => ../../../../binding
	rivaas.dev/middleware/accesslog => ../../accesslog
	rivaas.dev/middleware/recovery => ../../recovery
	rivaas.dev/middleware/requestid => ../../requestid
	rivaas.dev/router => ../../../router
)
