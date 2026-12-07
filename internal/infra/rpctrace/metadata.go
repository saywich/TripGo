package rpctrace

import "google.golang.org/grpc/metadata"

type Carrier metadata.MD

func (c Carrier) Get(key string) string {
	values := metadata.MD(c).Get(key)
	if len(values) == 0 {
		return ""
	}

	return values[0]
}

func (c Carrier) Set(key, value string) {
	metadata.MD(c).Set(key, value)
}

func (c Carrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for key := range c {
		keys = append(keys, key)
	}

	return keys
}
