package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/checkly/checkly-go-sdk/v2"
)

// sslMonitorTestRemoteBaseline is a complete security baseline, as the API
// returns it, in which every rule differs from its server default.
func sslMonitorTestRemoteBaseline() *checkly.SecurityBaseline {
	return &checkly.SecurityBaseline{
		Enabled:                 new(false),
		MinTLSVersion:           &checkly.SSLBaselineTLSRule{Value: checkly.TLSVersion13, Severity: checkly.SSLBaselineSeverityDegrade},
		MinKeySizeBits:          &checkly.SSLBaselineKeySizeRule{Value: 4096, Severity: checkly.SSLBaselineSeverityDegrade},
		WeakSignatureAlgorithm:  &checkly.SSLBaselineSeverityRule{Severity: checkly.SSLBaselineSeverityDegrade},
		WeakCipherSuite:         &checkly.SSLBaselineSeverityRule{Severity: checkly.SSLBaselineSeverityIgnore},
		KnownBadCA:              &checkly.SSLBaselineSeverityRule{Severity: checkly.SSLBaselineSeverityDegrade},
		RecommendedTLSVersion:   &checkly.SSLBaselineTLSRule{Value: checkly.TLSVersion12, Severity: checkly.SSLBaselineSeverityDegrade},
		RecommendedKeySizeBits:  &checkly.SSLBaselineKeySizeRule{Value: 8192, Severity: checkly.SSLBaselineSeverityFail},
		OCSPMustStapleRespected: &checkly.SSLBaselineSeverityRule{Severity: checkly.SSLBaselineSeverityFail},
		SCTPresent:              &checkly.SSLBaselineSeverityRule{Severity: checkly.SSLBaselineSeverityDegrade},
	}
}

// sslMonitorTestClientCertificate returns a request.client_certificate value.
func sslMonitorTestClientCertificate(mode string, id types.String) types.Object {
	return types.ObjectValueMust(sslMonitorClientCertificateAttrTypes, map[string]attr.Value{
		"mode":                  types.StringValue(mode),
		"client_certificate_id": id,
	})
}

// TestSSLMonitorClientCertificateFromObject asserts that every mode is sent,
// with "account_default" and a null client_certificate sent as "auto".
func TestSSLMonitorClientCertificateFromObject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	certID := "cert-id"

	for name, tc := range map[string]struct {
		cert     types.Object
		wantMode checkly.SSLClientCertificateMode
		wantID   *string
	}{
		"null":                    {cert: types.ObjectNull(sslMonitorClientCertificateAttrTypes), wantMode: "auto"},
		"account_default":         {cert: sslMonitorTestClientCertificate("account_default", types.StringNull()), wantMode: "auto"},
		"account_default with id": {cert: sslMonitorTestClientCertificate("account_default", types.StringValue(certID)), wantMode: "auto", wantID: &certID},
		"auto":                    {cert: sslMonitorTestClientCertificate("auto", types.StringNull()), wantMode: "auto"},
		"auto with id":            {cert: sslMonitorTestClientCertificate("auto", types.StringValue(certID)), wantMode: "auto", wantID: &certID},
		"explicit":                {cert: sslMonitorTestClientCertificate("explicit", types.StringValue(certID)), wantMode: "explicit", wantID: &certID},
		"none":                    {cert: sslMonitorTestClientCertificate("none", types.StringNull()), wantMode: "none"},
		"none with empty id":      {cert: sslMonitorTestClientCertificate("none", types.StringValue("")), wantMode: "none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var diags diag.Diagnostics
			model := sslMonitorPriorRequest(ctx, sslMonitorRequestToObject(ctx, checkly.SSLRequest{SSLConfig: checkly.SSLConfig{Hostname: "example.com"}}, types.ObjectNull(sslMonitorRequestAttrTypes), &diags), &diags)
			model.ClientCertificate = tc.cert
			obj, d := types.ObjectValueFrom(ctx, sslMonitorRequestAttrTypes, model)
			diags.Append(d...)

			got := sslMonitorRequestFromObject(ctx, obj, &diags)
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}
			if got.SSLConfig.ClientCertificateMode != tc.wantMode {
				t.Errorf("mode = %q, want %q", got.SSLConfig.ClientCertificateMode, tc.wantMode)
			}
			if diff := cmp.Diff(tc.wantID, got.SSLClientCertificateID); diff != "" {
				t.Errorf("unexpected certificate ID (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSSLMonitorClientCertificateToObject asserts that no mode and "auto"
// from the API keep a prior "auto" or "account_default" and are otherwise
// read as "account_default", and that other modes are read as returned.
func TestSSLMonitorClientCertificateToObject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	noPrior := types.ObjectNull(sslMonitorClientCertificateAttrTypes)
	prior := func(mode string) types.Object { return sslMonitorTestClientCertificate(mode, types.StringNull()) }

	for name, tc := range map[string]struct {
		remote checkly.SSLClientCertificateMode
		prior  types.Object
		want   string
	}{
		"no mode without prior":              {remote: "", prior: noPrior, want: "account_default"},
		"auto without prior":                 {remote: "auto", prior: noPrior, want: "account_default"},
		"no mode with prior auto":            {remote: "", prior: prior("auto"), want: "auto"},
		"auto with prior auto":               {remote: "auto", prior: prior("auto"), want: "auto"},
		"no mode with prior account_default": {remote: "", prior: prior("account_default"), want: "account_default"},
		"auto with prior account_default":    {remote: "auto", prior: prior("account_default"), want: "account_default"},
		"auto with prior none":               {remote: "auto", prior: prior("none"), want: "account_default"},
		"none with prior account_default":    {remote: "none", prior: prior("account_default"), want: "none"},
		"explicit with prior auto":           {remote: "explicit", prior: prior("auto"), want: "explicit"},
		"no mode with prior explicit":        {remote: "", prior: prior("explicit"), want: "account_default"},
		"none without prior":                 {remote: "none", prior: noPrior, want: "none"},
		"explicit with unknown prior":        {remote: "explicit", prior: types.ObjectUnknown(sslMonitorClientCertificateAttrTypes), want: "explicit"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var diags diag.Diagnostics
			got := sslMonitorClientCertificateToObject(ctx, checkly.SSLRequest{SSLConfig: checkly.SSLConfig{ClientCertificateMode: tc.remote}}, tc.prior, &diags)
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}
			want := sslMonitorTestClientCertificate(tc.want, types.StringNull())
			if !got.Equal(want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

// TestSSLMonitorClientCertificateToObjectID asserts that the API's
// certificate ID is read as returned, and that without one a prior empty ID
// is kept and any other prior ID is dropped.
func TestSSLMonitorClientCertificateToObjectID(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	remoteID := "remote-id"

	for name, tc := range map[string]struct {
		remote *string
		prior  types.String
		want   types.String
	}{
		"remote id":          {remote: &remoteID, prior: types.StringValue("prior-id"), want: types.StringValue(remoteID)},
		"prior empty id":     {prior: types.StringValue(""), want: types.StringValue("")},
		"prior id dropped":   {prior: types.StringValue("prior-id"), want: types.StringNull()},
		"prior unknown id":   {prior: types.StringUnknown(), want: types.StringNull()},
		"no remote no prior": {prior: types.StringNull(), want: types.StringNull()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var diags diag.Diagnostics
			r := checkly.SSLRequest{SSLConfig: checkly.SSLConfig{ClientCertificateMode: "explicit"}, SSLClientCertificateID: tc.remote}
			got := sslMonitorClientCertificateToObject(ctx, r, sslMonitorTestClientCertificate("explicit", tc.prior), &diags)
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}
			want := sslMonitorTestClientCertificate("explicit", tc.want)
			if !got.Equal(want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

// TestSSLMonitorClientCertificateValidator asserts that "explicit" requires a
// certificate ID, that "none" rejects one, and that an unknown ID passes.
func TestSSLMonitorClientCertificateValidator(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		value       types.Object
		wantError   string
		wantSummary string
	}{
		"null":                 {value: types.ObjectNull(sslMonitorClientCertificateAttrTypes)},
		"auto with id":         {value: sslMonitorTestClientCertificate("auto", types.StringValue("id"))},
		"explicit with id":     {value: sslMonitorTestClientCertificate("explicit", types.StringValue("id"))},
		"explicit unknown id":  {value: sslMonitorTestClientCertificate("explicit", types.StringUnknown())},
		"explicit without id":  {value: sslMonitorTestClientCertificate("explicit", types.StringNull()), wantError: `request.client_certificate.client_certificate_id is required when request.client_certificate.mode is "explicit".`, wantSummary: "Missing Client Certificate ID"},
		"explicit empty id":    {value: sslMonitorTestClientCertificate("explicit", types.StringValue("")), wantError: `request.client_certificate.client_certificate_id is required when request.client_certificate.mode is "explicit".`, wantSummary: "Missing Client Certificate ID"},
		"none without id":      {value: sslMonitorTestClientCertificate("none", types.StringNull())},
		"none empty id":        {value: sslMonitorTestClientCertificate("none", types.StringValue(""))},
		"none unknown id":      {value: sslMonitorTestClientCertificate("none", types.StringUnknown())},
		"unknown mode with id": {value: types.ObjectValueMust(sslMonitorClientCertificateAttrTypes, map[string]attr.Value{"mode": types.StringUnknown(), "client_certificate_id": types.StringValue("id")})},
		"none with id":         {value: sslMonitorTestClientCertificate("none", types.StringValue("id")), wantError: `request.client_certificate.client_certificate_id must not be set when request.client_certificate.mode is "none".`, wantSummary: "Unexpected Client Certificate ID"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			req := validator.ObjectRequest{
				Path:        path.Root("request").AtName("client_certificate"),
				ConfigValue: tc.value,
			}
			resp := &validator.ObjectResponse{}
			sslMonitorClientCertificateValidator{}.ValidateObject(context.Background(), req, resp)

			if tc.wantError == "" {
				if resp.Diagnostics.HasError() {
					t.Fatalf("unexpected error: %v", resp.Diagnostics)
				}
				return
			}
			if resp.Diagnostics.ErrorsCount() != 1 || resp.Diagnostics.Errors()[0].Detail() != tc.wantError {
				t.Fatalf("expected error %q, got %v", tc.wantError, resp.Diagnostics)
			}
			got := resp.Diagnostics.Errors()[0]
			if got.Summary() != tc.wantSummary {
				t.Errorf("summary = %q, want %q", got.Summary(), tc.wantSummary)
			}
			withPath, ok := got.(diag.DiagnosticWithPath)
			if wantPath := path.Root("request").AtName("client_certificate").AtName("client_certificate_id"); !ok || !withPath.Path().Equal(wantPath) {
				t.Errorf("error is not on %s: %v", wantPath, got)
			}
		})
	}
}

// TestSSLMonitorSecurityBaselineFromObject asserts that the security_baseline
// attribute expands into a payload carrying every rule, and that a null
// value leaves the baseline out of the payload.
func TestSSLMonitorSecurityBaselineFromObject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	var diags diag.Diagnostics

	if got := sslMonitorSecurityBaselineFromObject(ctx, types.ObjectNull(sslMonitorSecurityBaselineAttrTypes), &diags); got != nil {
		t.Fatalf("a null baseline must expand to nil, got %+v", got)
	}

	want := sslMonitorTestRemoteBaseline()
	got := sslMonitorSecurityBaselineFromObject(ctx, sslMonitorSecurityBaselineToObject(ctx, want, &diags), &diags)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("baseline did not round-trip (-want +got):\n%s", diff)
	}

	// The schema default expands to the server's default baseline.
	got = sslMonitorSecurityBaselineFromObject(ctx, sslMonitorSecurityBaselineToObject(ctx, nil, &diags), &diags)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if diff := cmp.Diff(&sslMonitorDefaultSecurityBaseline, got); diff != "" {
		t.Fatalf("default baseline did not expand to the server default (-want +got):\n%s", diff)
	}
}

// TestSSLMonitorSecurityBaselineToObject asserts that a missing baseline,
// enabled flag or rule (not expected from the API) converts to its default,
// while the rules the server returns keep the server's values.
func TestSSLMonitorSecurityBaselineToObject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	partial := sslMonitorTestRemoteBaseline()
	partial.Enabled = nil
	partial.MinKeySizeBits = nil

	partialWant := sslMonitorTestRemoteBaseline()
	partialWant.Enabled = new(true)
	partialWant.MinKeySizeBits = sslMonitorDefaultSecurityBaseline.MinKeySizeBits

	for name, tc := range map[string]struct {
		remote *checkly.SecurityBaseline
		want   *checkly.SecurityBaseline
	}{
		"nil baseline":                 {remote: nil, want: &sslMonitorDefaultSecurityBaseline},
		"nil enabled and nil key size": {remote: partial, want: partialWant},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var diags diag.Diagnostics
			got := sslMonitorSecurityBaselineFromObject(ctx, sslMonitorSecurityBaselineToObject(ctx, tc.remote, &diags), &diags)
			if diags.HasError() {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("unexpected baseline (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAccSSLMonitorRequiredFields(t *testing.T) {
	config := `resource "checkly_ssl_monitor" "test" {}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`The argument "name" is required, but no definition was found.`),
		},
		{
			// Terraform only reports the missing request attribute once
			// the other required attributes are present.
			Config: `
				resource "checkly_ssl_monitor" "test" {
					name      = "test-required-fields"
					activated = true
					frequency = 60
				}
			`,
			ExpectError: regexp.MustCompile(`The argument "request" is required, but no definition was found.`),
		},
	})
}

// TestAccSSLMonitorInvalidAssertionSource asserts a removed-grammar (or
// mistyped) assertion source fails at plan time instead of surfacing as an
// API error at apply time.
func TestAccSSLMonitorInvalidAssertionSource(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_ssl_monitor" "test" {
				  name      = "ssl-invalid-assertion-source"
				  activated = true
				  frequency = 60
				  locations = ["us-east-1"]
				  request = {
					hostname = "api.checklyhq.com"
					assertions = [{
					  source     = "CERT_EXPIRES_IN_DAYS"
					  comparison = "GREATER_THAN"
					  target     = "14"
					}]
				  }
				}
			`,
			ExpectError: regexp.MustCompile(`(?s)request\.assertions\[.*\]\.source\s+value\s+must\s+be\s+one\s+of`),
		},
	})
}

func TestAccSSLMonitorBasic(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: sslMonitor_basic,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"name",
					"SSL Monitor 1",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"activated",
					"true",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"frequency",
					"60",
				),
				resource.TestCheckTypeSetElemAttr(
					"checkly_ssl_monitor.test",
					"locations.*",
					"us-east-1",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"request.hostname",
					"api.checklyhq.com",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"request.alert_days_before_expiry",
					"30",
				),
			),
		},
	})
}

func TestAccSSLMonitorFull(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: sslMonitor_full,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"name",
					"sslMonitor_full",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"locations.#",
					"2",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"request.server_name",
					"api.checklyhq.com",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"request.handshake_timeout_ms",
					"10000",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"degraded_response_time",
					"3000",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"request.client_certificate.mode",
					"account_default",
				),
				resource.TestCheckResourceAttr(
					"checkly_ssl_monitor.test",
					"request.assertions.#",
					"2",
				),
				resource.TestCheckTypeSetElemNestedAttrs(
					"checkly_ssl_monitor.test",
					"request.assertions.*",
					map[string]string{
						"source":     "CERTIFICATE",
						"property":   "daysUntilExpiry",
						"comparison": "GREATER_THAN",
						"target":     "14",
					},
				),
				resource.TestCheckTypeSetElemNestedAttrs(
					"checkly_ssl_monitor.test",
					"request.assertions.*",
					map[string]string{
						"source":     "CONNECTION",
						"property":   "hostnameVerified",
						"comparison": "EQUALS",
						"target":     "true",
					},
				),
				resource.TestCheckResourceAttr("checkly_ssl_monitor.test", "request.security_baseline.enabled", "true"),
				sslMonitorCheckBaselineRule("min_tls_version", "TLS1.3", "degrade"),
				sslMonitorCheckBaselineRule("min_key_size_bits", "3072", "degrade"),
				sslMonitorCheckBaselineRule("weak_signature_algorithm", "", "degrade"),
				sslMonitorCheckBaselineRule("weak_cipher_suite", "", "degrade"),
				sslMonitorCheckBaselineRule("known_bad_ca", "", "degrade"),
				sslMonitorCheckBaselineRule("recommended_tls_version", "TLS1.2", "degrade"),
				sslMonitorCheckBaselineRule("recommended_key_size_bits", "4096", "degrade"),
				sslMonitorCheckBaselineRule("ocsp_must_staple_respected", "", "degrade"),
				sslMonitorCheckBaselineRule("sct_present", "", "fail"),
			),
		},
		{
			// The full config enumerates every baseline rule, including the
			// severity-only and advisory ones — a clean re-plan proves each
			// rule round-trips.
			Config:             sslMonitor_full,
			PlanOnly:           true,
			ExpectNonEmptyPlan: false,
		},
		{
			// State holds the server's full baseline, so an imported monitor
			// matches the state written by create.
			ResourceName:      "checkly_ssl_monitor.test",
			ImportState:       true,
			ImportStateVerify: true,
		},
		{
			// An import block with a config listing every rule plans no
			// changes.
			ResourceName:    "checkly_ssl_monitor.test",
			ImportState:     true,
			ImportStateKind: resource.ImportBlockWithID,
		},
	})
}

// TestAccSSLMonitorMinimalCleanReplan asserts that a config omitting every
// optional field (including the security_baseline and client_certificate
// attributes) applies, then re-plans with no diff.
func TestAccSSLMonitorMinimalCleanReplan(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: sslMonitor_minimal,
		},
		{
			Config:             sslMonitor_minimal,
			PlanOnly:           true,
			ExpectNonEmptyPlan: false,
		},
		{
			// An imported monitor without a configured baseline matches the
			// state written by create: both hold the server's default
			// baseline.
			ResourceName:      "checkly_ssl_monitor.test",
			ImportState:       true,
			ImportStateVerify: true,
		},
		{
			// An import block with a config that omits security_baseline
			// plans no changes: the schema default is the server default.
			ResourceName:    "checkly_ssl_monitor.test",
			ImportState:     true,
			ImportStateKind: resource.ImportBlockWithID,
		},
	})
}

// TestAccSSLMonitorClientCertificateMode exercises the client certificate
// modes: "none" applies and re-plans clean; "auto" is then applied in place; removing
// client_certificate plans "account_default", which the API stores as "auto";
// an import with a config that omits client_certificate plans no changes;
// and switching from "explicit" to "none" clears the certificate ID.
func TestAccSSLMonitorClientCertificateMode(t *testing.T) {
	const name = "checkly_ssl_monitor.test"

	checkAPIMode := func(want checkly.SSLClientCertificateMode) resource.TestCheckFunc {
		return sslMonitorCheckAPIClientCertificateMode(name, want)
	}

	accTestCase(t, []resource.TestStep{
		{
			Config: sslMonitorClientCertificateModeConfig("none"),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name, "request.client_certificate.mode", "none"),
				checkAPIMode(checkly.SSLClientCertificateMode("none")),
			),
		},
		{
			Config:             sslMonitorClientCertificateModeConfig("none"),
			PlanOnly:           true,
			ExpectNonEmptyPlan: false,
		},
		{
			Config: sslMonitorClientCertificateModeConfig("auto"),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name, "request.client_certificate.mode", "auto"),
				checkAPIMode(checkly.SSLClientCertificateModeAuto),
			),
		},
		{
			Config:             sslMonitorClientCertificateModeConfig("auto"),
			PlanOnly:           true,
			ExpectNonEmptyPlan: false,
		},
		{
			// From none, so that the next step stores auto only if the
			// provider sends it: an omitted mode is stored as no mode.
			Config: sslMonitorClientCertificateModeConfig("none"),
			Check:  checkAPIMode(checkly.SSLClientCertificateMode("none")),
		},
		{
			Config: sslMonitor_minimal,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name, "request.client_certificate.mode", "account_default"),
				checkAPIMode(checkly.SSLClientCertificateModeAuto),
			),
		},
		{
			Config:             sslMonitor_minimal,
			PlanOnly:           true,
			ExpectNonEmptyPlan: false,
		},
		{
			ResourceName:    name,
			ImportState:     true,
			ImportStateKind: resource.ImportBlockWithID,
		},
		{
			Config: sslMonitorClientCertificateExplicitConfig + sslMonitorTestCertificate,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name, "request.client_certificate.mode", "explicit"),
				resource.TestCheckResourceAttrPair(name, "request.client_certificate.client_certificate_id", "checkly_client_certificate.test", "id"),
				checkAPIMode(checkly.SSLClientCertificateModeExplicit),
			),
		},
		{
			// Switching from a pinned certificate to none clears the
			// certificate ID.
			Config: sslMonitorClientCertificateModeConfig("none") + sslMonitorTestCertificate,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name, "request.client_certificate.mode", "none"),
				resource.TestCheckNoResourceAttr(name, "request.client_certificate.client_certificate_id"),
				checkAPIMode(checkly.SSLClientCertificateMode("none")),
			),
		},
	})
}

// TestAccSSLMonitorClientCertificateNoneWithID asserts that "none" with a
// certificate ID fails the plan. It is a test of its own because the
// post-test destroy runs with the last step's configuration.
func TestAccSSLMonitorClientCertificateNoneWithID(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config:      sslMonitorClientCertificateNoneWithID,
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`Unexpected Client Certificate ID`),
		},
	})
}

// sslMonitorCheckBaselineRule checks the value and severity of a security
// baseline rule in state. An empty value skips the value check, for rules
// that have none.
func sslMonitorCheckBaselineRule(rule, value, severity string) resource.TestCheckFunc {
	const name = "checkly_ssl_monitor.test"
	prefix := "request.security_baseline." + rule + "."

	checks := []resource.TestCheckFunc{
		resource.TestCheckResourceAttr(name, prefix+"severity", severity),
	}
	if value != "" {
		checks = append(checks, resource.TestCheckResourceAttr(name, prefix+"value", value))
	}

	return resource.ComposeAggregateTestCheckFunc(checks...)
}

// sslMonitorCheckDefaultBaselineExcept checks that every security baseline
// rule except the named ones holds its server default in state.
func sslMonitorCheckDefaultBaselineExcept(except ...string) resource.TestCheckFunc {
	defaults := map[string][2]string{
		"min_tls_version":            {"TLS1.2", "fail"},
		"min_key_size_bits":          {"2048", "fail"},
		"weak_signature_algorithm":   {"", "fail"},
		"weak_cipher_suite":          {"", "fail"},
		"known_bad_ca":               {"", "fail"},
		"recommended_tls_version":    {"TLS1.3", "ignore"},
		"recommended_key_size_bits":  {"3072", "ignore"},
		"ocsp_must_staple_respected": {"", "ignore"},
		"sct_present":                {"", "ignore"},
	}
	for _, rule := range except {
		delete(defaults, rule)
	}

	var checks []resource.TestCheckFunc
	for rule, def := range defaults {
		checks = append(checks, sslMonitorCheckBaselineRule(rule, def[0], def[1]))
	}

	return resource.ComposeAggregateTestCheckFunc(checks...)
}

// TestAccSSLMonitorCustomSecurityBaseline exercises the security_baseline
// lifecycle: a partial baseline applies, holds the server defaults for the
// unlisted rules and re-plans clean; an import with the same config plans
// no changes; an external change to an unlisted rule shows up as drift;
// adding a rule works; removing a rule plans a reset to its default; and
// removing the whole attribute resets the baseline entirely.
func TestAccSSLMonitorCustomSecurityBaseline(t *testing.T) {
	const name = "checkly_ssl_monitor.test"

	var id string
	captureID := func(s *terraform.State) error {
		id = s.RootModule().Resources[name].Primary.ID
		return nil
	}

	accTestCase(t, []resource.TestStep{
		{
			// Partial baseline: one rule only.
			Config: sslMonitor_partialSecurityBaseline,
			Check: resource.ComposeTestCheckFunc(
				captureID,
				sslMonitorCheckBaselineRule("min_key_size_bits", "4096", "fail"),
				resource.TestCheckResourceAttr(name, "request.security_baseline.enabled", "true"),
				sslMonitorCheckDefaultBaselineExcept("min_key_size_bits"),
			),
		},
		{
			// The partial-baseline regression check: no perpetual diff.
			Config:             sslMonitor_partialSecurityBaseline,
			PlanOnly:           true,
			ExpectNonEmptyPlan: false,
		},
		{
			// An import block with a config listing one rule plans no
			// changes: the unlisted rules plan their defaults, which is
			// what the server holds.
			ResourceName:    name,
			ImportState:     true,
			ImportStateKind: resource.ImportBlockWithID,
		},
		{
			// A rule the config does not list is still drift-checked: a
			// change made outside Terraform plans an update back to the
			// default.
			PreConfig: func() {
				ctx := context.Background()
				client := testAccClient()
				monitor, err := client.GetSSLMonitor(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if monitor.Request.SSLConfig.SecurityBaseline == nil {
					t.Fatal("the API returned no security baseline")
				}
				monitor.Request.SSLConfig.SecurityBaseline.SCTPresent = &checkly.SSLBaselineSeverityRule{Severity: checkly.SSLBaselineSeverityDegrade}
				if _, err := client.UpdateSSLMonitor(ctx, id, *monitor); err != nil {
					t.Fatal(err)
				}
			},
			Config: sslMonitor_partialSecurityBaseline,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(name,
						tfjsonpath.New("request").AtMapKey("security_baseline").AtMapKey("sct_present").AtMapKey("severity"),
						knownvalue.StringExact("ignore")),
				},
			},
			Check: sslMonitorCheckBaselineRule("sct_present", "", "ignore"),
		},
		{
			// Add a second rule.
			Config: sslMonitor_twoRuleSecurityBaseline,
			Check: resource.ComposeTestCheckFunc(
				sslMonitorCheckBaselineRule("min_tls_version", "TLS1.3", "fail"),
				sslMonitorCheckBaselineRule("min_key_size_bits", "4096", "fail"),
			),
		},
		{
			// Remove the min_tls_version rule again: the plan resets it to
			// its default.
			Config: sslMonitor_partialSecurityBaseline,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(name,
						tfjsonpath.New("request").AtMapKey("security_baseline").AtMapKey("min_tls_version"),
						knownvalue.ObjectExact(map[string]knownvalue.Check{
							"value":    knownvalue.StringExact("TLS1.2"),
							"severity": knownvalue.StringExact("fail"),
						})),
				},
			},
			Check: resource.ComposeTestCheckFunc(
				sslMonitorCheckBaselineRule("min_key_size_bits", "4096", "fail"),
				sslMonitorCheckDefaultBaselineExcept("min_key_size_bits"),
			),
		},
		{
			Config:             sslMonitor_partialSecurityBaseline,
			PlanOnly:           true,
			ExpectNonEmptyPlan: false,
		},
		{
			// Disable baseline enforcement entirely. The server still returns
			// the full rule set with enabled=false, and the rule removed from
			// the config is reset to its default.
			Config: sslMonitor_disabledSecurityBaseline,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name, "request.security_baseline.enabled", "false"),
				sslMonitorCheckDefaultBaselineExcept(),
			),
		},
		{
			Config:             sslMonitor_disabledSecurityBaseline,
			PlanOnly:           true,
			ExpectNonEmptyPlan: false,
		},
		{
			// Remove the whole attribute: resets to the default baseline.
			Config: sslMonitor_minimal,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name, "request.security_baseline.enabled", "true"),
				sslMonitorCheckDefaultBaselineExcept(),
			),
		},
		{
			Config:             sslMonitor_minimal,
			PlanOnly:           true,
			ExpectNonEmptyPlan: false,
		},
	})
}

const sslMonitor_basic = `
	resource "checkly_ssl_monitor" "test" {
	  name      = "SSL Monitor 1"
	  activated = true
	  frequency = 60
	  locations = ["us-east-1"]
	  request = {
		hostname                 = "api.checklyhq.com"
		port                     = 443
		alert_days_before_expiry = 30
	  }
	}
`

// sslMonitor_full sets every optional attribute. Each security baseline rule
// has a value that differs from its default.
const sslMonitor_full = `
	resource "checkly_ssl_monitor" "test" {
	  name                   = "sslMonitor_full"
	  activated              = true
	  frequency              = 60
	  muted                  = true
	  degraded_response_time = 3000
	  max_response_time      = 10000
	  locations = [
		"us-east-1",
		"eu-central-1",
	  ]
	  request = {
		hostname                 = "api.checklyhq.com"
		port                     = 443
		server_name              = "api.checklyhq.com"
		ip_family                = "IPv4"
		skip_chain_validation    = false
		handshake_timeout_ms     = 10000
		alert_days_before_expiry = 20

		security_baseline = {
		  enabled = true
		  min_tls_version = {
			value    = "TLS1.3"
			severity = "degrade"
		  }
		  min_key_size_bits = {
			value    = 3072
			severity = "degrade"
		  }
		  weak_signature_algorithm = {
			severity = "degrade"
		  }
		  weak_cipher_suite = {
			severity = "degrade"
		  }
		  known_bad_ca = {
			severity = "degrade"
		  }
		  recommended_tls_version = {
			value    = "TLS1.2"
			severity = "degrade"
		  }
		  recommended_key_size_bits = {
			value    = 4096
			severity = "degrade"
		  }
		  ocsp_must_staple_respected = {
			severity = "degrade"
		  }
		  sct_present = {
			severity = "fail"
		  }
		}

		client_certificate = {
		  mode = "account_default"
		}

		assertions = [
		  {
			source     = "CERTIFICATE"
			property   = "daysUntilExpiry"
			comparison = "GREATER_THAN"
			target     = "14"
		  },
		  {
			source     = "CONNECTION"
			property   = "hostnameVerified"
			comparison = "EQUALS"
			target     = "true"
		  },
		]
	  }

	  alert_settings = {
		escalation_type = "RUN_BASED"
		reminders = {
		  amount   = 1
		  interval = 5
		}
		run_based_escalation = {
		  failed_run_threshold = 1
		}
	  }
	}
`

// sslMonitor_minimal omits every optional attribute; the server-side defaults
// (including the default security baseline) must not produce a re-plan diff.
const sslMonitor_minimal = `
	resource "checkly_ssl_monitor" "test" {
	  name      = "ssl-minimal"
	  activated = true
	  frequency = 60
	  locations = ["us-east-1"]
	  request = {
		hostname = "api.checklyhq.com"
	  }
	}
`

// sslMonitor_partialSecurityBaseline overrides a single rule; every other
// rule takes its server default.
const sslMonitor_partialSecurityBaseline = `
	resource "checkly_ssl_monitor" "test" {
	  name      = "ssl-custom-baseline"
	  activated = true
	  frequency = 60
	  locations = ["us-east-1"]
	  request = {
		hostname = "api.checklyhq.com"
		security_baseline = {
		  min_key_size_bits = {
			value = 4096
		  }
		}
	  }
	}
`

const sslMonitor_twoRuleSecurityBaseline = `
	resource "checkly_ssl_monitor" "test" {
	  name      = "ssl-custom-baseline"
	  activated = true
	  frequency = 60
	  locations = ["us-east-1"]
	  request = {
		hostname = "api.checklyhq.com"
		security_baseline = {
		  min_key_size_bits = {
			value = 4096
		  }
		  min_tls_version = {
			value = "TLS1.3"
		  }
		}
	  }
	}
`

// sslMonitor_disabledSecurityBaseline disables the baseline without listing
// any rule.
const sslMonitor_disabledSecurityBaseline = `
	resource "checkly_ssl_monitor" "test" {
	  name      = "ssl-custom-baseline"
	  activated = true
	  frequency = 60
	  locations = ["us-east-1"]
	  request = {
		hostname = "api.checklyhq.com"
		security_baseline = {
		  enabled = false
		}
	  }
	}
`

func sslMonitorClientCertificateModeConfig(mode string) string {
	return fmt.Sprintf(`
	resource "checkly_ssl_monitor" "test" {
	  name      = "ssl-client-certificate-mode"
	  activated = true
	  frequency = 60
	  locations = ["us-east-1"]
	  request = {
		hostname = "api.checklyhq.com"
		client_certificate = {
		  mode = %q
		}
	  }
	}
`, mode)
}

const sslMonitorClientCertificateNoneWithID = `
	resource "checkly_ssl_monitor" "none_with_id" {
	  name      = "ssl-client-certificate-none-with-id"
	  activated = true
	  frequency = 60
	  locations = ["us-east-1"]
	  request = {
		hostname = "api.checklyhq.com"
		client_certificate = {
		  mode                  = "none"
		  client_certificate_id = "00000000-0000-0000-0000-000000000000"
		}
	  }
	}
`

const sslMonitorClientCertificateExplicitConfig = `
	resource "checkly_ssl_monitor" "test" {
	  name      = "ssl-client-certificate-mode"
	  activated = true
	  frequency = 60
	  locations = ["us-east-1"]
	  request = {
		hostname = "api.checklyhq.com"
		client_certificate = {
		  mode                  = "explicit"
		  client_certificate_id = checkly_client_certificate.test.id
		}
	  }
	}
`

// sslMonitorTestCertificate is the upgrade tests' client certificate under a
// path of its own.
var sslMonitorTestCertificate = strings.ReplaceAll(upgradeCertificate, "{{id}}", upgradeRunID+"-ssl-client-certificate-mode")

// sslMonitorCheckAPIClientCertificateMode checks the client certificate mode
// that the API stores for the SSL monitor at address.
func sslMonitorCheckAPIClientCertificateMode(address string, want checkly.SSLClientCertificateMode) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return fmt.Errorf("%s not found in state", address)
		}
		monitor, err := testAccClient().GetSSLMonitor(context.Background(), rs.Primary.ID)
		if err != nil {
			return err
		}
		if got := monitor.Request.SSLConfig.ClientCertificateMode; got != want {
			return fmt.Errorf("API mode = %q, want %q", got, want)
		}
		return nil
	}
}
