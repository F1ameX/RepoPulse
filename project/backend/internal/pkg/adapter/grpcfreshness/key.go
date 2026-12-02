// Package grpcfreshness bridges the internal freshness contract and its gRPC message.
package grpcfreshness

import (
	"encoding/json"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	common "github.com/F1ameX/RepoPulse/project/backend/pkg/proto/common/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func Encode(key domain.FreshnessKey) (*common.FreshnessKey, error) {
	raw, err := json.Marshal(key)
	if err != nil {
		return nil, err
	}
	message := &common.FreshnessKey{}
	if err := protojson.Unmarshal(raw, message); err != nil {
		return nil, err
	}
	return message, nil
}

func Decode(message *common.FreshnessKey) (domain.FreshnessKey, error) {
	var key domain.FreshnessKey
	if message == nil {
		return key, nil
	}
	raw, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(message)
	if err != nil {
		return key, err
	}
	if err := json.Unmarshal(raw, &key); err != nil {
		return domain.FreshnessKey{}, err
	}
	return key, nil
}
