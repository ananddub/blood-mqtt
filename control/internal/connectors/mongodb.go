package connectors

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

type mongoSink struct {
	client *mongo.Client
	coll   *mongo.Collection
}

func newMongo(cfg config.Bridge) (Connector, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid url")
	}
	db := strings.Trim(u.Path, "/")
	if db == "" {
		return nil, errors.New("the url must name a database: mongodb://host/database")
	}
	// Connect does not dial.
	client, err := mongo.Connect(options.Client().ApplyURI(cfg.URL).SetAppName("blood-mqtt").
		SetMaxPoolSize(workers * 2).SetServerSelectionTimeout(sendTimeout))
	if err != nil {
		return nil, errors.New("invalid MongoDB url")
	}
	return &mongoSink{client, client.Database(db).Collection(cfg.Target)}, nil
}

func (s *mongoSink) Send(ctx context.Context, m types.Message) error {
	doc := bson.M{"topic": m.Topic, "qos": int32(m.QoS), "clientid": m.ClientID, "timestamp": time.Now()}
	if text, ok := m.Text(); ok {
		doc["payload"] = text
	} else {
		doc["payload"] = bson.Binary{Data: m.Payload}
	}
	_, err := s.coll.InsertOne(ctx, doc)
	return err
}

// Check asks for the database's collections, which needs a working login.
func (s *mongoSink) Check(ctx context.Context) error {
	_, err := s.coll.Database().ListCollectionNames(ctx, bson.M{"name": s.coll.Name()})
	return err
}

func (s *mongoSink) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.client.Disconnect(ctx)
}
