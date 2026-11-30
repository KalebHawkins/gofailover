package cmd

import (
	"bytes"
	"fmt"
	"os"

	"github.com/KalebHawkins/gofailover/crm"
	"github.com/spf13/cobra"
)

// statusCmd represents the status command
var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Return the status of a cluster and its nodes",
	Long: `Return the status of a cluster and its nodes.

With --health-check, the command also checks the nodes and resources. It
prints "Cluster is healthy" or the problem it found, and exits 1 if the
cluster is not healthy.`,
	Run: func(cmd *cobra.Command, args []string) {
		var cs crm.ClusterStatus
		var err error

		// If the file flag is specified we parse our data from a test xml file.
		// Otherwise we pull the cluster status from `crm_mon -fA1 --as-xml`.
		if file != "" {
			cs, err = statusFromFile(file)
		} else {
			cs, err = clusterStatusNow()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		fmt.Println(cs)

		if checkHealth {
			if err := isClusterHealthy(cs); err != nil {
				fmt.Fprintln(os.Stderr, "Cluster is not healthy:", err)
				os.Exit(1)
			}
			fmt.Println("Cluster is healthy")
		}
	},
}

var file string
var checkHealth bool

func init() {
	rootCmd.AddCommand(statusCmd)

	statusCmd.Flags().StringVarP(&file, "file", "f", "", "file to pull status from")
	statusCmd.Flags().BoolVarP(&checkHealth, "health-check", "", false, "performs health check on the cluster")
}

// statusFromFile reads the cluster status from a saved `crm_mon --as-xml` file.
func statusFromFile(filePath string) (crm.ClusterStatus, error) {
	f, err := os.ReadFile(filePath)
	if err != nil {
		return crm.ClusterStatus{}, err
	}
	return getClusterStatus(bytes.NewReader(f))
}
