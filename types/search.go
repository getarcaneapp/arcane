package types

type (
	SearchRequest struct {
		Query string `json:"query" binding:"required,min=1"`
	}

	SearchResponse struct {
		Query   string     `json:"query"`
		Results []Category `json:"results"`
		Count   int        `json:"count"`
	}

	ResourceSearchResult struct {
		Type          string `json:"type" doc:"Resource type, such as container or swarm-service"`
		ID            string `json:"id" doc:"Resource ID"`
		Name          string `json:"name" doc:"Display name"`
		Detail        string `json:"detail,omitempty" doc:"State, status, driver or role of the resource"`
		EnvironmentID string `json:"environmentId,omitempty" doc:"Environment the resource lives in; empty for manager-wide resources"`
		TargetType    string `json:"targetType,omitempty" doc:"Type of the resource a backup belongs to"`
		TargetID      string `json:"targetId,omitempty" doc:"ID of the resource a backup belongs to; empty when it no longer exists"`
		CreatedAt     string `json:"createdAt,omitempty" doc:"Creation time of a backup"`
	}
)
