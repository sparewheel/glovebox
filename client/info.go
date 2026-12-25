package client

import (
	"context"

	"github.com/sparewheel/glovebox/protocol"
)

/*
InfoItem is one fact about the server, such as keys or uptime_seconds.
*/
type InfoItem struct {
	Name, Value string
}

/*
@Info returns the state of the server. Later versions may add items, so look
them up by name.
*/
func (c *Client) Info(ctx context.Context) ([]InfoItem, error) {
	reply, err := c.do(ctx, protocol.Info{})

	if err != nil {
		return nil, err
	}

	pairs, err := reply.Pairs()

	if err != nil {
		return nil, err
	}

	items := make([]InfoItem, len(pairs))

	for i, p := range pairs {
		items[i] = InfoItem{Name: p.Field, Value: string(p.Value)}
	}

	return items, nil
}
