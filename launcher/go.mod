module ikemenonline

go 1.24.0

require (
	github.com/pion/ice/v4 v4.0.10
	github.com/pion/logging v0.2.4
	github.com/pion/stun/v3 v3.0.0
	github.com/pion/webrtc/v4 v4.1.4
)

require (
	github.com/google/uuid v1.6.0 // indirect
	github.com/pion/datachannel v1.5.10 // indirect
	github.com/pion/dtls/v3 v3.0.7 // indirect
	github.com/pion/interceptor v0.1.40 // indirect
	github.com/pion/mdns/v2 v2.0.7 // indirect
	github.com/pion/randutil v0.1.0 // indirect
	github.com/pion/rtcp v1.2.15 // indirect
	github.com/pion/rtp v1.8.21 // indirect
	github.com/pion/sctp v1.8.39 // indirect
	github.com/pion/sdp/v3 v3.0.15 // indirect
	github.com/pion/srtp/v3 v3.0.7 // indirect
	github.com/pion/transport/v3 v3.0.7 // indirect
	github.com/pion/turn/v4 v4.1.1 // indirect
	github.com/wlynxg/anet v0.0.5 // indirect
	golang.org/x/crypto v0.36.0 // indirect
	golang.org/x/net v0.35.0 // indirect
	golang.org/x/sys v0.31.0 // indirect
)

replace (
	golang.org/x/crypto => github.com/golang/crypto v0.36.0
	golang.org/x/mod => github.com/golang/mod v0.24.0
	golang.org/x/net => github.com/golang/net v0.38.0
	golang.org/x/sync => github.com/golang/sync v0.12.0
	golang.org/x/sys => github.com/golang/sys v0.31.0
	golang.org/x/term => github.com/golang/term v0.30.0
	golang.org/x/text => github.com/golang/text v0.23.0
	golang.org/x/time => github.com/golang/time v0.10.0
	golang.org/x/tools => github.com/golang/tools v0.31.0
	gopkg.in/yaml.v3 => github.com/go-yaml/yaml/v3 v3.0.1
)
