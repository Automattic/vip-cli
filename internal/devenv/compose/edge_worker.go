package compose

const (
	EdgeRuntime      = "edge-worker-runtime"
	EdgeGateway      = "edge-worker-gateway"
	EdgeGatewayImage = "nginx:1.31.6-alpine@sha256:adad2ae9204d0fd7a34f40299bc838c3782be1293b10005eac4315ff5a1abf4e"
)

func addEdgeWorker(p *Project, v View) {
	sockets := VolumeMount{Short: "edge-worker-sockets:/sockets"}
	p.Volumes["edge-worker-sockets"] = &TopLevelVolume{}
	origin := p.Services["nginx"]
	gateway := &Service{
		Image:      EdgeGatewayImage,
		Entrypoint: `nginx -g "daemon off;"`,
		Networks:   []string{ProxyNetwork},
		Labels:     origin.Labels,
		DependsOn:  map[string]DependsOn{"nginx": {Condition: "service_started"}, EdgeRuntime: {Condition: "service_started"}},
		Volumes:    []VolumeMount{sockets, {Short: "./" + v.EdgeWorkerDir + "/gateway.conf:/etc/nginx/nginx.conf:ro"}},
	}
	// WordPress has a private Unix listener. Looking up "nginx" from the
	// shared Traefik network could select another slug's web server.
	origin.Labels = nil
	origin.Networks = backendNetworks()
	origin.Volumes = append(origin.Volumes, sockets, VolumeMount{Short: "./edge-worker/origin.conf:/etc/nginx/conf.extra/edge-worker.conf:ro"})
	p.Services[EdgeGateway] = gateway
	p.Services[EdgeRuntime] = &Service{
		Image:       "ghcr.io/automattic/vip-container-images/edge-workers-runtime:23ff383f323e",
		NetworkMode: "none",
		Volumes:     []VolumeMount{sockets, {Short: "./" + v.EdgeWorkerDir + "/workers:/workers:ro"}},
	}
}
