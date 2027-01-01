package auth

import (
	"errors"
	"net/netip"
	"time"
)

type Ban struct {
	By     string `json:"by" validate:"required,oneof=clientid ip"` // clientid, ip
	Value  string `json:"value" validate:"required,maxbytes=1024"`
	Reason string `json:"reason,omitempty"`
	Until  int64  `json:"until,omitempty"` // unix seconds, 0 for good
}

func (b *Ban) Validate() error {
	switch b.By {
	case "clientid":
		if b.Value == "" || len(b.Value) > 1024 {
			return errors.New("name the client id")
		}
	case "ip":
		ip, err := netip.ParseAddr(b.Value)
		if err != nil {
			return errors.New("not an IP address")
		}
		b.Value = ip.Unmap().String()
	default:
		return errors.New("by must be clientid or ip")
	}
	return nil
}

func (b Ban) Live(now time.Time) bool { return b.Until == 0 || now.Unix() < b.Until }
