package destination

import (
	"strings"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	RemoteDestination struct {
		database.BaseModel

		Name            string `json:"name" gorm:"column:name;type:text;not null;uniqueIndex" sortable:"true"`
		Type            string `json:"type" gorm:"column:type;type:text;not null;default:s3" sortable:"true"`
		Endpoint        string `json:"endpoint,omitempty" gorm:"column:endpoint;type:text" sortable:"true"`
		Bucket          string `json:"bucket" gorm:"column:bucket;type:text;not null" sortable:"true"`
		Region          string `json:"region" gorm:"column:region;type:text;not null" sortable:"true"`
		AccessKeyID     string `json:"accessKeyId" gorm:"column:access_key_id;type:text;not null" sortable:"true"`
		SecretAccessKey string `json:"-" gorm:"column:secret_access_key;type:text;not null"`
		HostKey         string `json:"hostKey,omitempty" gorm:"column:host_key;type:text;not null"`
		Prefix          string `json:"prefix,omitempty" gorm:"column:prefix;type:text" sortable:"true"`
		UseSSL          bool   `json:"useSsl" gorm:"column:use_ssl;not null" sortable:"true"`
		ForcePathStyle  bool   `json:"forcePathStyle" gorm:"column:force_path_style;not null" sortable:"true"`
	}
)

func (RemoteDestination) TableName() string {
	return "s3_destinations"
}

func (d RemoteDestination) ToDTO() types.RemoteDestination {
	return types.RemoteDestination{
		ID:               d.ID,
		Name:             d.Name,
		Type:             d.Type,
		Endpoint:         d.Endpoint,
		Bucket:           d.Bucket,
		Region:           d.Region,
		AccessKeyID:      d.AccessKeyID,
		HostKey:          d.HostKey,
		Prefix:           d.Prefix,
		UseSSL:           d.UseSSL,
		ForcePathStyle:   d.ForcePathStyle,
		SecretConfigured: strings.TrimSpace(d.SecretAccessKey) != "",
		CreatedAt:        d.CreatedAt,
		UpdatedAt:        d.UpdatedAt,
	}
}

func (d RemoteDestination) ToSync(secretAccessKey string) types.RemoteDestination {
	return types.RemoteDestination{
		ID:              d.ID,
		Name:            d.Name,
		Type:            kit.Ternary(d.Type == types.RemoteDestinationTypeS3, "", d.Type),
		Endpoint:        d.Endpoint,
		Bucket:          d.Bucket,
		Region:          d.Region,
		AccessKeyID:     d.AccessKeyID,
		SecretAccessKey: secretAccessKey,
		HostKey:         d.HostKey,
		Prefix:          d.Prefix,
		UseSSL:          d.UseSSL,
		ForcePathStyle:  d.ForcePathStyle,
		CreatedAt:       d.CreatedAt,
		UpdatedAt:       d.UpdatedAt,
	}
}
