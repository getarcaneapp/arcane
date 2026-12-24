package workspace

import (
	"testing"

	"github.com/go-openapi/testify/v2/require"
)

func TestValidateUploadIndices(t *testing.T) {
	valid := []UploadReference{
		{Operation: "create_file", UploadIndex: new(1)},
		{Operation: "create_folder"},
		{Operation: "update_file", UploadIndex: new(0)},
	}
	require.NoError(t, ValidateUploadIndices(valid, 2, "create_file", "update_file"))

	tests := []struct {
		name        string
		message     string
		changes     []UploadReference
		uploadCount int
	}{
		{name: "missing", changes: []UploadReference{{Operation: "create_file"}}, uploadCount: 0, message: "required"},
		{name: "unexpected", changes: []UploadReference{{Operation: "delete", UploadIndex: new(0)}}, uploadCount: 1, message: "not allowed"},
		{name: "negative", changes: []UploadReference{{Operation: "create_file", UploadIndex: new(-1)}}, uploadCount: 1, message: "out of range"},
		{name: "out of range", changes: []UploadReference{{Operation: "create_file", UploadIndex: new(1)}}, uploadCount: 1, message: "out of range"},
		{
			name: "duplicate",
			changes: []UploadReference{
				{
					Operation:   "create_file",
					UploadIndex: new(0),
				},
				{
					Operation:   "update_file",
					UploadIndex: new(0),
				},
			},
			uploadCount: 1,
			message:     "duplicated",
		},
		{name: "unused", changes: []UploadReference{{Operation: "create_file", UploadIndex: new(0)}}, uploadCount: 2, message: "unused"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateUploadIndices(test.changes, test.uploadCount, "create_file", "update_file")
			require.ErrorContains(t, err, test.message)
		})
	}
}
