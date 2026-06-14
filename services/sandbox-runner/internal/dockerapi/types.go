package dockerapi

// ContainerSpec is the body for POST /containers/create.
type ContainerSpec struct {
	Image            string              `json:"Image"`
	Cmd              []string            `json:"Cmd,omitempty"`
	WorkingDir       string              `json:"WorkingDir,omitempty"`
	Env              []string            `json:"Env,omitempty"`
	ExposedPorts     map[string]struct{} `json:"ExposedPorts,omitempty"`
	HostConfig       HostConfig          `json:"HostConfig"`
	NetworkingConfig *NetworkingConfig   `json:"NetworkingConfig,omitempty"`
}

// HostConfig maps to Docker's HostConfig. Binds uses the "src:dst[:options]"
// shorthand understood by all Docker API versions.
type HostConfig struct {
	Binds        []string                `json:"Binds,omitempty"`
	NetworkMode  string                  `json:"NetworkMode,omitempty"`
	Memory       int64                   `json:"Memory,omitempty"`  // bytes
	NanoCPUs     int64                   `json:"NanoCPUs,omitempty"`
	Runtime      string                  `json:"Runtime,omitempty"` // "runsc" for gVisor
	PortBindings map[string][]PortBinding `json:"PortBindings,omitempty"`
}

// PortBinding maps to a single host port binding entry.
type PortBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

// NetworkingConfig attaches the container to named networks at creation time.
type NetworkingConfig struct {
	EndpointsConfig map[string]*EndpointSettings `json:"EndpointsConfig"`
}

// EndpointSettings is intentionally minimal — we only need to attach the
// container to the network; no static IP or alias configuration is required.
type EndpointSettings struct{}

// ContainerCreateResponse is the body returned by POST /containers/create.
type ContainerCreateResponse struct {
	ID       string   `json:"Id"`
	Warnings []string `json:"Warnings"`
}

// ContainerWaitResponse is the body returned by POST /containers/{id}/wait.
type ContainerWaitResponse struct {
	StatusCode int64 `json:"StatusCode"`
	Error      *struct {
		Message string `json:"Message"`
	} `json:"Error,omitempty"`
}

// NetworkSummary is one element of the GET /networks response array.
type NetworkSummary struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

// NetworkCreateRequest is the body for POST /networks/create.
type NetworkCreateRequest struct {
	Name   string `json:"Name"`
	Driver string `json:"Driver"`
}

// NetworkCreateResponse is the body returned by POST /networks/create.
type NetworkCreateResponse struct {
	ID      string `json:"Id"`
	Warning string `json:"Warning"`
}
