package main

import (
	"context"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/lyrolab/terraform-provider-cotto/internal/provider"
)

var version = "dev"

func main() {
	if err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/lyrolab/cotto",
	}); err != nil {
		log.Fatal("Could not start the Cotto provider")
	}
}
