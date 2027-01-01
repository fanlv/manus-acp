package manus

import "context"

type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	var resp struct {
		Data []Project `json:"data"`
	}
	err := c.get(ctx, "project.list", nil, &resp)
	return resp.Data, err
}
