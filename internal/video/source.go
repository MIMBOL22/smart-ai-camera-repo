package video

import "context"

// Source produces JPEG frames and publishes them until ctx is canceled or a
// fatal error occurs.
type Source interface {
	Name() string
	Run(ctx context.Context, publish func(jpeg []byte)) error
}
