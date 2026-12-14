package fleetclient

import (
	"context"
	"net/url"

	"marshal/internal/acpclient"
	"marshal/web/bridge/contract"
)

// ShowFloor says whether the Floor is on screen (Floor D6). The factory's poll
// reads it to choose its pace.
func (c *Client) ShowFloor(shown bool) { c.floorShown.Store(shown) }

// FactoryItem is one work item in full, with the routing the bridge derived for
// it.
func (c *Client) FactoryItem(ctx context.Context, id string) (acpclient.FactoryItemView, error) {
	var out acpclient.FactoryItemView
	err := c.getAction(ctx, "/api/factory/items/"+url.PathEscape(id), &out)
	return out, err
}

// FactoryCommand sends one command to a work item and answers the item as the
// bridge left it. A refusal is the bridge's own sentence: the bridge decides
// what an item allows (Floor D2).
func (c *Client) FactoryCommand(ctx context.Context, id string, cmd contract.FactoryCommand) (contract.FactoryItem, error) {
	var out struct {
		Item contract.FactoryItem `json:"item"`
	}
	err := c.post(ctx, "/api/factory/items/"+url.PathEscape(id)+"/commands", cmd, &out)
	return out.Item, err
}
