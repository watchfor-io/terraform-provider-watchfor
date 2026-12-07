package client

import (
	"context"
	"net/http"
	"net/url"
	"sync"
)

// Variable is an organization variable or secret as the API returns it.
type Variable struct {
	Name   string `json:"name"`
	Secret bool   `json:"secret"`
	// Value is nil for a secret: the API never returns one.
	Value *string `json:"value"`
	// UpdatedAt is an RFC 3339 timestamp, the only one a variable has.
	// Sweepers use it; it is not part of the resource.
	UpdatedAt string `json:"updated_at"`
}

// VariablePut is the body of PUT /variables/{name}. A nil Secret keeps what
// an existing variable is and makes a new one a plain variable. A nil Value
// keeps the stored value of an existing secret.
type VariablePut struct {
	Value  *string `json:"value,omitempty"`
	Secret *bool   `json:"secret,omitempty"`
}

func variablePath(name string) string {
	return "/variables/" + url.PathEscape(name)
}

// variableList is the answer of GET /variables, kept for the life of a
// client that has bulk reads on (see Config.BulkRead): the API has no
// request for one variable, so without it a refresh of n variables would
// read the whole list n times.
type variableList struct {
	mu     sync.Mutex
	loaded bool
	all    []Variable
}

// variableLists holds one variableList per client with bulk reads on. It is
// a package variable so that this file is everything variables need.
var variableLists sync.Map // *Client → *variableList

func (c *Client) variableList() *variableList {
	if c.bulk == nil {
		return nil
	}
	list, _ := variableLists.LoadOrStore(c, &variableList{})
	cached, _ := list.(*variableList)
	return cached
}

func (c *Client) forgetVariables() {
	if list := c.variableList(); list != nil {
		list.mu.Lock()
		list.loaded, list.all = false, nil
		list.mu.Unlock()
	}
}

// ListVariables returns every variable and secret of the organization,
// sorted by name. The API returns this list whole.
func (c *Client) ListVariables(ctx context.Context) ([]Variable, error) {
	return listUnpaged[Variable](ctx, c, "/variables")
}

// GetVariable reads one variable. The API has no request for a single
// variable: this reads the list, once per client where bulk reads are on.
// A name that is not in the list is a 404 (IsNotFound).
func (c *Client) GetVariable(ctx context.Context, name string) (*Variable, error) {
	var all []Variable
	if list := c.variableList(); list != nil {
		// Holding the lock while reading makes concurrent refreshes share
		// one request.
		list.mu.Lock()
		if !list.loaded {
			fetched, err := c.ListVariables(ctx)
			if err != nil {
				list.mu.Unlock()
				return nil, err
			}
			list.all, list.loaded = fetched, true
		}
		all = list.all
		list.mu.Unlock()
	} else {
		fetched, err := c.ListVariables(ctx)
		if err != nil {
			return nil, err
		}
		all = fetched
	}
	for i := range all {
		if all[i].Name == name {
			v := all[i]
			return &v, nil
		}
	}
	return nil, notListed("/variables", "Variable "+name)
}

// PutVariable creates the variable or replaces its value. The API cannot be
// told to create only: a caller that must not overwrite checks with
// ListVariables first.
func (c *Client) PutVariable(ctx context.Context, name string, in VariablePut) (*Variable, error) {
	c.forgetVariables()
	var out Variable
	if err := c.do(ctx, request{method: http.MethodPut, path: variablePath(name), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteVariable deletes a variable. Checks that read it get nothing for it
// from their next run. A variable that is already gone is not an error.
func (c *Client) DeleteVariable(ctx context.Context, name string) error {
	c.forgetVariables()
	err := c.do(ctx, request{method: http.MethodDelete, path: variablePath(name)})
	if IsNotFound(err) {
		return nil
	}
	return err
}
