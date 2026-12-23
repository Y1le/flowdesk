package main

// Install trusted adapters before constructing the HTTP handler and starting
// workers. Both processes must use the same approved account configuration.
// A zero value leaves every external integration disconnected.
type serviceAdapters struct {
	replyImport ReplyImportProvider
	proxy       ProxyProvider
	accounts    []HostedAuthorizationProvider
	messaging   ChannelBotProvider
	hosting     map[string]hostingAdapter
	media       aiToolMedia
	apps        map[string]storeProvider
}
