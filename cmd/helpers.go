package cmd

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/smtp"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/KalebHawkins/gofailover/crm"
	"github.com/spf13/viper"
)

// ? May implement an interface system in a later version...
// ? right now this is an over complication of the code
// type Cluster interface {
// 	failoverCmd()
// 	getPrimaryNode() (string, error)
// 	healthCheck()
// 	handleError(error, crm.ClusterStatus)
// 	startFailover()
// 	handleSuccess()
// }

// Email Stuff
var (
	emailFrom string
	emailTo   []string
	smtpHost  string
	smtpPort  string
)

// generateDayMap is used to populate a global `dayMap` variable.
// This function is called only one in the `root.go` `rootCMD` `init()`
// function.
func generateDayMap() {
	dayMap = make(map[string][]int)

	var i int
	for i = 1; i <= daysIn(time.Now().Month()); i++ {
		newDate := time.Date(time.Now().Year(), time.Now().Month(), i, 0, 0, 0, 0, time.Local)

		if newDate.Month() != time.Now().Month() {
			break
		}

		dayMap[newDate.Weekday().String()] = append(dayMap[newDate.Weekday().String()], i)
	}
}

// getDay will return the ordinal day as an int and the weekday as a string
// based on the `t time.Time` parameter passed to it. The oridnal day would be
// which weekday of the month it is for example if it were to pass a time object where
// it were the 2nd Sunday of the month the function would return the values `2` and `Sunday`.
func getDay(t time.Time) (int, string) {

	var whichDay int
	var weekDay string

	for k, v := range dayMap {
		for i, n := range v {
			if k == t.Weekday().String() && n == t.Day() {
				whichDay = i + 1
				weekDay = k
			}
		}
	}

	return whichDay, weekDay
}

// daysIn returns the last day of the month providing how many days are in month provided.
func daysIn(m time.Month) int {
	return time.Date(time.Now().Year(), m+1, 0, 0, 0, 0, 0, time.Local).Day()
}

// execCmd runs a system command through bash and returns its standard output.
// Set `streamStdOut` to true to print the output of a long-running command as it
// arrives. Every program in the command line, including each stage of a
// pipeline, must be in $PATH. A command that cannot start or that exits
// non-zero returns an error that includes its standard error.
func execCmd(cmd string, streamStdOut bool) (string, error) {
	for _, prog := range commandsIn(cmd) {
		if _, err := exec.LookPath(prog); err != nil {
			return "", fmt.Errorf("failed to execute command `%s`: %v was not found in $PATH", cmd, prog)
		}
	}

	osCmd := exec.Command("bash", "-c", cmd)

	var stderr bytes.Buffer
	osCmd.Stderr = &stderr

	stdout, err := osCmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("failed to execute command `%s`: %w", cmd, err)
	}

	if err := osCmd.Start(); err != nil {
		return "", fmt.Errorf("failed to execute command `%s`: %w", cmd, err)
	}

	var out strings.Builder
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		if streamStdOut {
			fmt.Println(scanner.Text())
		}
		out.WriteString(scanner.Text())
		out.WriteString("\n")
	}
	scanErr := scanner.Err()

	if err := osCmd.Wait(); err != nil {
		return out.String(), fmt.Errorf("command `%s` failed: %w\n%s", cmd, err, strings.TrimSpace(stderr.String()))
	}
	if scanErr != nil {
		return out.String(), fmt.Errorf("failed to read the output of `%s`: %w", cmd, scanErr)
	}

	return out.String(), nil
}

// commandsIn returns the program name of each stage of a shell command line,
// for example ["yes", "pg-rex_switchover"] for "yes | pg-rex_switchover".
func commandsIn(cmd string) []string {
	var progs []string
	for _, stage := range strings.FieldsFunc(cmd, func(r rune) bool {
		return r == '|' || r == ';' || r == '&'
	}) {
		if f := strings.Fields(stage); len(f) > 0 {
			progs = append(progs, f[0])
		}
	}
	return progs
}

// clusterStatusNow reads the live cluster status with `crm_mon -fA1 --as-xml`.
func clusterStatusNow() (crm.ClusterStatus, error) {
	out, err := execCmd("crm_mon -fA1 --as-xml", false)
	if err != nil {
		return crm.ClusterStatus{}, err
	}
	return getClusterStatus(strings.NewReader(out))
}

// targetWeekday returns the weekday set by `whatDay` in the configuration, in
// the form time.Weekday.String() uses, for example "Sunday". An empty value
// means Sunday. The value is not case-sensitive.
func targetWeekday() (string, error) {
	day := strings.TrimSpace(viper.GetString("whatDay"))
	if day == "" {
		return time.Sunday.String(), nil
	}
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(day, d.String()) {
			return d.String(), nil
		}
	}
	return "", fmt.Errorf("`whatDay` is %q, which is not a weekday name such as Sunday", day)
}

// getClusterStatus provided a reader containing the xml output from the command `crm_mon --as-xml`
// will return a `crm.ClusterStatus` object. This object will contain cluster data such as nodes, node status,
// resrouces, etc. (See `../crm/types.go`  for more information on the `crm.ClusterStatus` object.)
func getClusterStatus(r io.Reader) (crm.ClusterStatus, error) {
	var cs crm.ClusterStatus
	data, err := io.ReadAll(r)
	if err != nil {
		return cs, fmt.Errorf("failed to read the cluster status: %w", err)
	}
	if err := xml.Unmarshal(data, &cs); err != nil {
		return cs, fmt.Errorf("failed to parse the cluster status XML: %w", err)
	}
	return cs, nil
}

// isResourceHealthy returns true if a resource is active, not blocked, and not failed.
func isResourceHealthy(active, blocked, failed bool) bool {
	return active && !blocked && !failed
}

// isNodeHealthy returns true if a cluster node is in an online status only.
// This function is called in the `isClusterHealthy` function.
func isNodeHealthy(n crm.Node) bool {
	return n.Online && !n.Standby && !n.Maintenance && !n.Pending && !n.Unclean && !n.Shutdown
}

// isClusterHealthy returns nil if every node is healthy (see `isNodeHealthy`) and
// every resource is healthy (see `isResourceHealthy`). It does not check node
// attributes. Each cluster type checks its own attributes.
func isClusterHealthy(cs crm.ClusterStatus) error {

	for _, n := range cs.Nodes {
		if !isNodeHealthy(n) {
			return fmt.Errorf("%v is in an unhealthy state", n.Name)
		}
	}

	for _, r := range cs.Resources.StandAlone {
		if !isResourceHealthy(r.Active, r.Blocked, r.Failed) {
			return fmt.Errorf("resource %v is not in a healthy state", r.Name)
		}
	}

	for _, g := range cs.Resources.Groups {
		for _, r := range g.Resources {
			if !isResourceHealthy(r.Active, r.Blocked, r.Failed) {
				return fmt.Errorf("resource %v is not in a healthy state", r.Name)
			}
		}
	}

	for _, c := range cs.Resources.Cloned {
		for _, r := range c.Resources {
			if !isResourceHealthy(r.Active, r.Blocked, r.Failed) {
				return fmt.Errorf("resource %v is not in a healthy state", r.Name)
			}
		}
	}

	return nil
}

// sendEmail sends an email message. The message is passed to the function as a string
// and sent using the provided configuration.
// Example config:
// 	email:
//     to:
//       - example@example.com
//     from: someone@example.com
//     smtpHost: smtp.example.com
//     smtpPort: 25
func sendEmail(msg string) {
	emailFrom = viper.GetString("email.from")
	emailTo = viper.GetStringSlice("email.to")
	smtpHost = viper.GetString("email.smtpHost")
	smtpPort = viper.GetString("email.smtpPort")
	subjectLine := viper.GetString("email.subject")

	if emailFrom == "" || len(emailTo) == 0 || smtpHost == "" || smtpPort == "" {
		fmt.Fprintf(os.Stderr, "email properties have not been set in the configuration file.\nNo emails will be sent out!\nMessage:\n%s\n", msg)
		return
	}

	// Message.
	mailMessage := []byte("Subject: " + subjectLine + "\r\n\r\n" + msg)

	// Sending email.
	err := smtp.SendMail(smtpHost+":"+smtpPort, nil, emailFrom, emailTo, mailMessage)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to send email: %v\nMessage:\n%s\n", err, msg)
	}
}
