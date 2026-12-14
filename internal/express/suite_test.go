package express_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestExpress(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Express")
}
