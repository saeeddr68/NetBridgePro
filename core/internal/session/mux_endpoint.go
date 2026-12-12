package session

// IsMultiplex reports whether the endpoint uses MUX authentication.
func (e *Endpoint) IsMultiplex() bool {
	return e != nil && e.mux
}

// IsServer reports the authenticated endpoint role.
func (e *Endpoint) IsServer() bool {
	return e != nil && e.server
}
