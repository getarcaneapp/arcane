package gitrepo

import "getarcane.dev/arcane/v3/internal/database"

type (
	GitCredential struct {
		database.BaseModel
		Name     string `gorm:"unique"`
		Host     string
		AuthType string
		Secret   string `json:"-"`
		Managed  bool
	}

	GitRepository struct {
		database.BaseModel

		CredentialID *string `json:"credentialId,omitempty"`
		Description  *string `json:"description,omitempty" sortable:"true"`

		Name                   string `json:"name" sortable:"true" search:"git,repository,repo,source,version,control,github,gitlab,bitbucket"`
		URL                    string `json:"url" sortable:"true" search:"url,git,clone,remote,https,ssh"`
		Provider               string `json:"provider" sortable:"true" search:"provider,forge,github,gitlab,gitea,forgejo,bitbucket"`
		AuthType               string `json:"authType" sortable:"true" search:"auth,authentication,credentials,token,ssh,http"` // none, http, ssh
		Username               string `json:"username" sortable:"true" search:"username,user,login,account"`
		Token                  string `json:"token" search:"token,password,credentials,secret,auth"` // encrypted
		SSHKey                 string `json:"sshKey" search:"ssh,key,private,public,certificate"`    // encrypted
		SSHHostKeyVerification string `json:"sshHostKeyVerification" gorm:"default:accept_new"`      // strict, accept_new, skip
		CommitAuthorName       string `json:"commitAuthorName" gorm:"column:commit_author_name"`
		CommitAuthorEmail      string `json:"commitAuthorEmail" gorm:"column:commit_author_email"`
		SigningKey             string `json:"signingKey" gorm:"column:signing_key"`                      // encrypted
		SigningKeyPassphrase   string `json:"signingKeyPassphrase" gorm:"column:signing_key_passphrase"` // encrypted
		Enabled                bool   `json:"enabled" sortable:"true" search:"enabled,active,disabled"`
	}
)

func (GitRepository) TableName() string {
	return "git_repositories"
}

func (r GitRepository) HasToken() bool {
	return r.Token != ""
}

func (r GitRepository) HasSshKey() bool {
	return r.SSHKey != ""
}

func (r GitRepository) HasSigningKey() bool {
	return r.SigningKey != ""
}
