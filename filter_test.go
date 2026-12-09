package scim_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/elimity-com/scim"
	"github.com/elimity-com/scim/optional"
	"github.com/elimity-com/scim/schema"
)

func Test_Group_Filter(t *testing.T) {
	s := newTestServerForFilter(t)

	tests := []struct {
		name                string
		filter              string
		expectedDisplayName string
	}{
		{name: "Happy path", filter: "displayName eq \"testGroup\"", expectedDisplayName: "testGroup"},
		{name: "Happy path with plus sign", filter: "displayName eq \"testGroup+test\"", expectedDisplayName: "testGroup+test"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/Groups?filter="+url.QueryEscape(tt.filter), nil)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)

			bytes, err := io.ReadAll(w.Result().Body)
			if err != nil {
				t.Fatal(err)
			}

			if w.Result().StatusCode != http.StatusOK {
				t.Fatal(w.Result().StatusCode, string(bytes))
			}

			var result map[string]interface{}
			if err := json.Unmarshal(bytes, &result); err != nil {
				t.Fatal(err)
			}

			resources, ok := result["Resources"].([]interface{})
			if !ok {
				t.Fatal("Resources is not the right type or missing")
			}

			if len(resources) != 1 {
				t.Fatal("one Resource expected")
			}

			firstResource, ok := resources[0].(map[string]interface{})
			if !ok {
				t.Fatal("first Resource is not the right type or missing")
			}

			displayName, ok := firstResource["displayName"].(string)
			if !ok {
				t.Fatal("displayName is not the right type or missing")
			}

			if displayName != tt.expectedDisplayName {
				t.Fatal("displayName not eq " + displayName)
			}
		})
	}
}

func Test_User_Filter(t *testing.T) {
	s := newTestServerForFilter(t)

	tests := []struct {
		name             string
		filter           string
		expectedUserName string
	}{
		{name: "Happy path", filter: "userName eq \"testUser\"", expectedUserName: "testUser"},
		{name: "Happy path with plus sign", filter: "userName eq \"testUser+test\"", expectedUserName: "testUser+test"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/Users?filter="+url.QueryEscape(tt.filter), nil)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)

			bytes, err := io.ReadAll(w.Result().Body)
			if err != nil {
				t.Fatal(err)
			}

			if w.Result().StatusCode != http.StatusOK {
				t.Fatal(w.Result().StatusCode, string(bytes))
			}

			var result map[string]interface{}
			if err := json.Unmarshal(bytes, &result); err != nil {
				t.Fatal(err)
			}

			resources, ok := result["Resources"].([]interface{})
			if !ok {
				t.Fatal("Resources is not the right type or missing")
			}

			if len(resources) != 1 {
				t.Fatal("one Resource expected")
			}

			firstResource, ok := resources[0].(map[string]interface{})
			if !ok {
				t.Fatal("first Resource is not the right type or missing")
			}

			userName, ok := firstResource["userName"].(string)
			if !ok {
				t.Fatal("userName is not the right type or missing")
			}

			if userName != tt.expectedUserName {
				t.Fatal("userName not eq " + userName)
			}
		})
	}
}

func Test_User_Filter_InvalidValuePath(t *testing.T) {
	s := newTestServerForFilter(t)

	r := httptest.NewRequest(http.MethodGet, `/Users?filter=`+url.QueryEscape(`unknown[type eq "work"]`), nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)

	resp := w.Result()
	defer func() { _ = resp.Body.Close() }()

	bytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d: %s", resp.StatusCode, string(bytes))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(bytes, &result); err != nil {
		t.Fatal(err)
	}
	if result["scimType"] != "invalidFilter" {
		t.Fatalf("expected scimType invalidFilter, got %v", result["scimType"])
	}
}

func Test_User_Filter_MixedSchema(t *testing.T) {
	extSchema := schema.Schema{
		ID: "urn:example:ext:2.0:User",
		Attributes: []schema.CoreAttribute{
			schema.ComplexCoreAttribute(schema.ComplexParams{
				Name:        "items",
				MultiValued: true,
				SubAttributes: []schema.SimpleParams{
					schema.SimpleStringParams(schema.StringParams{Name: "code"}),
				},
			}),
		},
	}

	s, err := scim.NewServer(
		&scim.ServerArgs{
			ServiceProviderConfig: &scim.ServiceProviderConfig{},
			ResourceTypes: []scim.ResourceType{
				{
					ID:          optional.NewString("User"),
					Name:        "User",
					Endpoint:    "/Users",
					Description: optional.NewString("User Account"),
					Schema:      schema.CoreUserSchema(),
					SchemaExtensions: []scim.SchemaExtension{
						{Schema: extSchema},
					},
					Handler: &testResourceHandler{
						data: map[string]testData{
							"0001": {
								attributes: map[string]interface{}{
									"userName": "testUser",
									"urn:example:ext:2.0:User": map[string]interface{}{
										"items": []interface{}{
											map[string]interface{}{"code": "a"},
										},
									},
								},
							},
						},
						schema: schema.CoreUserSchema(),
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		filter     string
		wantStatus int
		wantType   string
	}{
		{
			name:       "valid mixed core and extension valuePath",
			filter:     `userName eq "testUser" and urn:example:ext:2.0:User:items[code eq "a"]`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "invalid nested extension sub-attribute",
			filter:     `userName eq "testUser" and urn:example:ext:2.0:User:items[unknown eq "a"]`,
			wantStatus: http.StatusBadRequest,
			wantType:   "invalidFilter",
		},
		{
			name:       "invalid unknown valuePath in compound filter",
			filter:     `userName eq "testUser" and unknown[type eq "work"]`,
			wantStatus: http.StatusBadRequest,
			wantType:   "invalidFilter",
		},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, `/Users?filter=`+url.QueryEscape(tc.filter), nil)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)

			resp := w.Result()
			defer func() { _ = resp.Body.Close() }()

			bytes, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}

			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("expected status %d, got %d: %s", tc.wantStatus, resp.StatusCode, string(bytes))
			}

			if tc.wantType != "" {
				var result map[string]interface{}
				if err := json.Unmarshal(bytes, &result); err != nil {
					t.Fatal(err)
				}
				if result["scimType"] != tc.wantType {
					t.Fatalf("expected scimType %s, got %v", tc.wantType, result["scimType"])
				}
			}
		})
	}
}

// newTestServerForFilter creates a new test server with a User and Group resource type
// or fails the test if an error occurs.
func newTestServerForFilter(t *testing.T) scim.Server {
	s, err := scim.NewServer(
		&scim.ServerArgs{
			ServiceProviderConfig: &scim.ServiceProviderConfig{},
			ResourceTypes: []scim.ResourceType{
				{
					ID:          optional.NewString("User"),
					Name:        "User",
					Endpoint:    "/Users",
					Description: optional.NewString("User Account"),
					Schema:      schema.CoreUserSchema(),
					Handler: &testResourceHandler{
						data: map[string]testData{
							"0001": {attributes: map[string]interface{}{"userName": "testUser"}},
							"0002": {attributes: map[string]interface{}{"userName": "testUser+test"}},
						},
						schema: schema.CoreUserSchema(),
					},
				},
				{
					ID:          optional.NewString("Group"),
					Name:        "Group",
					Endpoint:    "/Groups",
					Description: optional.NewString("Group"),
					Schema:      schema.CoreGroupSchema(),
					Handler: &testResourceHandler{
						data: map[string]testData{
							"0001": {attributes: map[string]interface{}{"displayName": "testGroup"}},
							"0002": {attributes: map[string]interface{}{"displayName": "testGroup+test"}},
						},
						schema: schema.CoreGroupSchema(),
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
