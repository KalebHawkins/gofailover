package cmd

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/KalebHawkins/gofailover/crm"
	"github.com/spf13/viper"
)

const healthyXML = `<crm_mon>
  <nodes>
    <node name="node1" online="true" standby="false" maintenance="false" pending="false" unclean="false" shutdown="false"/>
    <node name="node2" online="true" standby="false" maintenance="false" pending="false" unclean="false" shutdown="false"/>
  </nodes>
  <resources>
    <group id="dwgrp">
      <resource id="vip" resource_agent="ocf::heartbeat:IPaddr2" role="Started" active="true" blocked="false" managed="true" failed="false">
        <node name="node1"/>
      </resource>
    </group>
  </resources>
</crm_mon>`

func parse(t *testing.T, x string) crm.ClusterStatus {
	t.Helper()
	cs, err := getClusterStatus(strings.NewReader(x))
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func TestIsClusterHealthy(t *testing.T) {
	if err := isClusterHealthy(parse(t, healthyXML)); err != nil {
		t.Fatalf("healthy cluster reported unhealthy: %v", err)
	}

	// Each of these alone must make the cluster unhealthy. The old check
	// required all three at once.
	for _, bad := range []string{`active="false"`, `blocked="true"`, `failed="true"`} {
		attr := strings.SplitN(bad, "=", 2)[0]
		x := strings.Replace(healthyXML, attr+`="`+map[string]string{"active": "true", "blocked": "false", "failed": "false"}[attr]+`"`, bad, 1)
		if err := isClusterHealthy(parse(t, x)); err == nil {
			t.Errorf("resource with %s reported healthy", bad)
		}
	}
}

func TestGetClusterStatusBadXML(t *testing.T) {
	if _, err := getClusterStatus(strings.NewReader("<crm_mon>")); err == nil {
		t.Fatal("expected an error for truncated XML")
	}
}

func TestDeviceWISEPrimaryNodeEmptyGroup(t *testing.T) {
	x := strings.Replace(healthyXML, `<node name="node1"/>`, ``, 1)
	dwc := DeviceWISECluster{clusterStatus: parse(t, x)}
	if _, err := dwc.getPrimaryNode(); err == nil {
		t.Fatal("expected an error when dwgrp runs on no node")
	}

	dwc.clusterStatus.Resources.Groups[0].Resources = nil
	if _, err := dwc.getPrimaryNode(); err == nil {
		t.Fatal("expected an error for an empty dwgrp")
	}

	dwc.clusterStatus = parse(t, healthyXML)
	if n, err := dwc.getPrimaryNode(); err != nil || n != "node1" {
		t.Fatalf("got %q, %v; want node1", n, err)
	}
}

func TestTargetWeekday(t *testing.T) {
	defer viper.Reset()
	for in, want := range map[string]string{"": "Sunday", "SUNDAY": "Sunday", " monday ": "Monday", "Saturday": "Saturday"} {
		viper.Set("whatDay", in)
		got, err := targetWeekday()
		if err != nil || got != want {
			t.Errorf("whatDay %q: got %q, %v; want %q", in, got, err, want)
		}
	}
	viper.Set("whatDay", "Sun")
	if _, err := targetWeekday(); err == nil {
		t.Error("expected an error for whatDay Sun")
	}
}

func TestCommandsIn(t *testing.T) {
	got := commandsIn("yes | pg-rex_switchover")
	if want := []string{"yes", "pg-rex_switchover"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGetDay(t *testing.T) {
	now := time.Now()
	first := time.Date(now.Year(), now.Month(), 1, 12, 0, 0, 0, time.Local)
	if n, wd := getDay(first); n != 1 || wd != first.Weekday().String() {
		t.Errorf("day 1: got %d %s", n, wd)
	}
	if n, _ := getDay(first.AddDate(0, 0, 7)); n != 2 {
		t.Errorf("day 8: got ordinal %d, want 2", n)
	}
}
