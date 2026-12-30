package client_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log"
	"os"

	"github.com/rafal-zelek/motortown-mod-federation/client"
)

func ExampleVerifyAsset() {
	file, err := os.ReadFile("app.exe")
	if err != nil {
		log.Fatal(err)
	}
	bundle, err := os.ReadFile("app.exe.sigstore.json")
	if err != nil {
		log.Fatal(err)
	}
	err = client.VerifyAsset(context.Background(), "sigstore", bundle, fmt.Sprintf("%x", sha256.Sum256(file)), client.AssetOrigin{
		RepositoryID: "1508953090", OwnerID: "39090390",
		Workflow: ".github/workflows/publish.yml", Ref: "refs/tags/v1.2.3",
	})
	if err != nil {
		log.Fatal(client.KindOf(err), ": ", err)
	}
	fmt.Println("attested")
}
