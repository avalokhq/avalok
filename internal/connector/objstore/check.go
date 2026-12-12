package objstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// StaleAfter marks a source Degraded when its newest object is older than this. It is purely
// informational (the source may just be quiet).
const StaleAfter = 24 * time.Hour

// Check implements connector.Checker: the prefix (or fixed object) must be readable.
func (c *Connector) Check(ctx context.Context) model.Status {
	now := time.Now()
	st := model.Status{CheckedAt: &now}
	var obj *Object
	var err error
	if c.opts.Source.Path != "" {
		obj, err = c.opts.Store.Stat(ctx, c.opts.Source.Path)
	} else {
		obj, _, err = Newest(ctx, c.opts.Store, c.opts.Source.Prefix, c.opts.Source.Match)
	}
	switch {
	case errors.Is(err, connector.ErrNotFound):
		st.Health = model.HealthDegraded
		if c.opts.Source.Path != "" {
			st.Message = c.opts.Source.Path + " does not exist (yet)"
		} else {
			st.Message = "no objects under " + c.opts.Display + " yet"
		}
	case err != nil:
		st.Health = model.HealthDown
		st.Message = describe(c.opts.Store, err)
	default:
		age := now.Sub(obj.Modified)
		st.Health = model.HealthOK
		st.Message = fmt.Sprintf("newest object %s (%s)", Ago(age), obj.Key)
		if age > StaleAfter {
			st.Health = model.HealthDegraded
			st.Message = fmt.Sprintf("newest object %s (%s); nothing new for over 24h", Ago(age), obj.Key)
		}
	}
	return st
}

// Ago formats a duration like "just now", "45s ago", "2m ago", "3h ago", "4d ago".
func Ago(d time.Duration) string {
	switch {
	case d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
