// Command mgit is a tiny git-like CLI backed by the GitHub Git
// Data API. All logic lives in internal/mgit; this is only the
// entry point so `go install github.com/zakonet/mgit/cmd/mgit`
// produces the mgit binary.
package main

import "github.com/zakonet/mgit/internal/mgit"

func main() {
	mgit.Main()
}
