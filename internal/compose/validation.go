package compose

import (
	"fmt"

	"github.com/distribution/reference"
)

// ValidateEffective checks config sources, images and Init Job mounts in the effective Compose definition.
// The path is optional when the definition is supplied without a source file.
func ValidateEffective(desired Compose, path string) error {
	issues := validateConfigSources(desired.Configs)
	for _, service := range desired.Services {
		issue := ValidationIssue{ResourceType: validationResourceService, ResourceName: service.Name, Field: "image"}
		if service.Image == "" {
			issue.Code = IssueCodeRequired
			issue.Message = "required"
		} else if _, err := reference.ParseNormalizedNamed(service.Image); err != nil {
			issue.Code = IssueCodeInvalidValue
			issue.Message = fmt.Sprintf("invalid reference %q", service.Image)
		}
		if issue.Code != "" {
			issues = append(issues, issue)
		}
		for i, job := range service.InitJobs {
			if err := job.ValidateObjectRefs(); err != nil {
				issues = append(issues, ValidationIssue{
					ResourceType: validationResourceService,
					ResourceName: service.Name,
					Field:        fmt.Sprintf("x-init-deploy-jobs[%d]", i),
					Code:         IssueCodeInvalidValue,
					Message:      err.Error(),
				})
			}
		}
	}
	if len(issues) != 0 {
		return &ValidateComposeError{FilePath: path, Issues: issues}
	}
	return nil
}

func validateConfigSources(configs Configs) []ValidationIssue {
	var issues []ValidationIssue
	for alias, config := range configs {
		if config == nil || config.Content == nil {
			continue
		}
		issue := ValidationIssue{
			ResourceType: "config", ResourceName: alias, Field: "content", Code: IssueCodeInvalidValue,
		}
		switch {
		case config.External:
			issue.Message = "cannot be used with external: true"
		case config.File != "":
			issue.Message = "cannot be combined with file"
		default:
			continue
		}
		issues = append(issues, issue)
	}
	return issues
}
