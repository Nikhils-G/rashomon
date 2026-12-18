module github.com/Nikhils-G/rashomon/oracle/wasmspike

go 1.23

require (
	github.com/compose-spec/compose-go/v2 v2.9.1
	github.com/docker/cli v29.1.3+incompatible
	github.com/sirupsen/logrus v1.9.0
)

require golang.org/x/sys v0.5.0 // indirect

replace github.com/sirupsen/logrus => ./logrusstub
