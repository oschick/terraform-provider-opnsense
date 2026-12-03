package acmeclient

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func Resources(ctx context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		newAccountResource,
		newValidationResource,
		newActionResource,
		newCertificateResource,
	}
}
