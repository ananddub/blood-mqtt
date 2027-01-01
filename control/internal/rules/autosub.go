package rules

type AutoSub struct {
	Topic string `json:"topic" validate:"required"`
	QoS   int    `json:"qos" validate:"min=0,max=2"`
}
