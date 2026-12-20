package application

import (
	"context"
	"errors"
	"io"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

// Marketplace 需要包存储和旧注册表；缺少任一项时启动失败。
func TestConnectMarketplaceRequiresPackagesAndLegacySkills(t *testing.T) {
	t.Parallel()
	marketplace, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	var blobs capabilityregistry.BlobStore = noBlobs{}
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	if err = connectMarketplace(marketplace, blobs, registry, mcpendpoint.Policy{AllowPlaintext: true}); err != nil {
		t.Fatal(err)
	}
	if err = connectMarketplace(marketplace, nil, registry, mcpendpoint.Policy{}); err == nil {
		t.Fatal("missing package store accepted")
	}
	if err = connectMarketplace(marketplace, blobs, nil, mcpendpoint.Policy{}); err == nil {
		t.Fatal("missing legacy registry accepted")
	}
}

// noBlobs 满足 BlobStore；接线测试不读写包。
type noBlobs struct{}

func (noBlobs) Put(context.Context, io.Reader, int64) (capabilityregistry.Blob, error) {
	return capabilityregistry.Blob{}, errors.New("not used")
}

func (noBlobs) Open(context.Context, string) (io.ReadCloser, capabilityregistry.Blob, error) {
	return nil, capabilityregistry.Blob{}, errors.New("not used")
}
