package s3

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestConfigurationValidateRequiresRegionOnlyForAWS(t *testing.T) {
	configuration := Configuration{Name: "Offsite", Bucket: "backups", AccessKeyID: "access-key", SecretAccessKey: "secret-key"}
	require.EqualError(t, configuration.Validate(true), "region is required for AWS S3")

	configuration.Endpoint = "s3.example.com"
	require.NoError(t, configuration.Validate(true))
}

func TestValidateEndpoint(t *testing.T) {
	require.NoError(t, ValidateEndpoint(""))
	require.NoError(t, ValidateEndpoint("minio.internal:9000"))
	require.NoError(t, ValidateEndpoint("http://10.0.0.5:9000"))
	require.NoError(t, ValidateEndpoint("https://s3.example.com"))

	require.ErrorContains(t, ValidateEndpoint("ftp://s3.example.com"), "only http and https")
	require.ErrorContains(t, ValidateEndpoint("https://user:pass@s3.example.com"), "credentials in the URL")
	require.ErrorContains(t, ValidateEndpoint("https://s3.example.com?x=1"), "query strings and fragments")
	require.ErrorContains(t, ValidateEndpoint("https://s3.example.com#frag"), "query strings and fragments")
	require.ErrorContains(t, ValidateEndpoint("https://"), "host is required")
}

func TestConfigurationRusticEnvironment(t *testing.T) {
	configuration := Configuration{
		Endpoint:        "http://s3.example.com/",
		Bucket:          "backups",
		AccessKeyID:     "access-key",
		SecretAccessKey: "secret-key",
		Prefix:          "/production/",
		UseSSL:          true,
		ForcePathStyle:  false,
	}

	require.Equal(t, []string{
		"RUSTIC_REPOSITORY=opendal:s3",
		"RUSTIC_REPO_OPT_BUCKET=backups",
		"RUSTIC_REPO_OPT_ROOT=/production/arcane-volume-backups/instance-1",
		"AWS_ACCESS_KEY_ID=access-key",
		"AWS_SECRET_ACCESS_KEY=secret-key",
		"AWS_EC2_METADATA_DISABLED=true",
		"OPENDAL_CHECKSUM_ALGORITHM=md5",
		"RUSTIC_REPO_OPT_ENDPOINT=https://s3.example.com",
		"RUSTIC_REPO_OPT_REGION=us-east-1",
		"AWS_REGION=us-east-1",
		"OPENDAL_ENABLE_VIRTUAL_HOST_STYLE=true",
	}, configuration.RusticEnvironment("arcane-volume-backups", "instance-1"))

	regional := Configuration{
		Endpoint:        "https://eu-005.example.com",
		Bucket:          "backups",
		Region:          "eu-005",
		AccessKeyID:     "access-key",
		SecretAccessKey: "secret-key",
		UseSSL:          true,
		ForcePathStyle:  true,
	}

	require.Equal(t, []string{
		"RUSTIC_REPOSITORY=opendal:s3",
		"RUSTIC_REPO_OPT_BUCKET=backups",
		"RUSTIC_REPO_OPT_ROOT=/arcane-volume-backups",
		"AWS_ACCESS_KEY_ID=access-key",
		"AWS_SECRET_ACCESS_KEY=secret-key",
		"AWS_EC2_METADATA_DISABLED=true",
		"OPENDAL_CHECKSUM_ALGORITHM=md5",
		"RUSTIC_REPO_OPT_ENDPOINT=https://eu-005.example.com",
		"RUSTIC_REPO_OPT_REGION=eu-005",
		"AWS_REGION=eu-005",
	}, regional.RusticEnvironment("arcane-volume-backups"))
}

func TestConfigurationEndpointURLCaseInsensitiveScheme(t *testing.T) {
	require.NoError(t, ValidateEndpoint("HTTPS://s3.example.com/"))
	require.NoError(t, ValidateEndpoint("HTTP://minio.internal:9000/"))

	require.Equal(t, "https://s3.example.com", Configuration{Endpoint: "HTTPS://s3.example.com/", UseSSL: true}.EndpointURL())
	require.Equal(t, "http://minio.internal:9000", Configuration{Endpoint: "HTTP://minio.internal:9000/", UseSSL: false}.EndpointURL())
	require.Equal(t, "http://s3.example.com", Configuration{Endpoint: "Https://s3.example.com", UseSSL: false}.EndpointURL())

	env := Configuration{
		Endpoint:        "HTTPS://s3.example.com/",
		Bucket:          "backups",
		AccessKeyID:     "access-key",
		SecretAccessKey: "secret-key",
		UseSSL:          true,
	}.RusticEnvironment("backups")
	require.Contains(t, env, "RUSTIC_REPO_OPT_ENDPOINT=https://s3.example.com")
}
