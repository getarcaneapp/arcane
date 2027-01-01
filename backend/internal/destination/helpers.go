package destination

import (
	"strings"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

func toDTO(d *database.RemoteDestination) types.RemoteDestination {
	return types.RemoteDestination{
		ID:               d.ID,
		Name:             d.Name,
		Type:             d.Type,
		Endpoint:         kit.FromPtr(d.Endpoint),
		Bucket:           d.Bucket,
		Region:           d.Region,
		AccessKeyID:      d.AccessKeyID,
		HostKey:          d.HostKey,
		Prefix:           kit.FromPtr(d.Prefix),
		UseSSL:           d.UseSSL,
		ForcePathStyle:   d.ForcePathStyle,
		SecretConfigured: strings.TrimSpace(d.SecretAccessKey) != "",
		CreatedAt:        d.CreatedAt,
		UpdatedAt:        d.UpdatedAt,
	}
}

func ToSync(d database.RemoteDestination, secretAccessKey string) types.RemoteDestination {
	return types.RemoteDestination{
		ID:              d.ID,
		Name:            d.Name,
		Type:            kit.Ternary(d.Type == types.RemoteDestinationTypeS3, "", d.Type),
		Endpoint:        kit.FromPtr(d.Endpoint),
		Bucket:          d.Bucket,
		Region:          d.Region,
		AccessKeyID:     d.AccessKeyID,
		SecretAccessKey: secretAccessKey,
		HostKey:         d.HostKey,
		Prefix:          kit.FromPtr(d.Prefix),
		UseSSL:          d.UseSSL,
		ForcePathStyle:  d.ForcePathStyle,
		CreatedAt:       d.CreatedAt,
		UpdatedAt:       d.UpdatedAt,
	}
}
