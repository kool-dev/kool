package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/redact"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// HTTPRequester interface holds the methods to execute HTTP requests
type HTTPRequester interface {
	Do(*http.Request) (*http.Response, error)
}

var httpRequester HTTPRequester = &http.Client{CheckRedirect: keepCredentialsHome}

// keepCredentialsHome follows a redirect only to the same scheme and host:
// Go would otherwise send the Authorization header on to a subdomain, or
// from https down to http
func keepCredentialsHome(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}

	first := via[0].URL
	if req.URL.Scheme != first.Scheme || !strings.EqualFold(req.URL.Host, first.Host) {
		return http.ErrUseLastResponse
	}

	return nil
}

// verboseOutput is where --verbose prints the API calls and responses,
// always with credentials redacted
var verboseOutput io.Writer = os.Stderr

// Endpoint interface encapsulates the behaviour necessary for consuming
// an API endpoint
type Endpoint interface {
	SetPath(string)
	SetResponseReceiver(interface{})
	DoCall() error
	Body() url.Values
	Query() url.Values
	SetRawBody(io.Reader)
	SetContentType(string)
	SetContext(context.Context)
	StatusCode() int

	PostFile(string, string, string) error
	PostField(string, string) error
}

// DefaultEndpoint holds common data and logic for making API calls
type DefaultEndpoint struct {
	method, path string
	contentType  string
	response     interface{}
	query, body  url.Values
	rawBody      io.Reader
	env          environment.EnvStorage
	statusCode   int
	ctx          context.Context

	postBodyBuff bytes.Buffer
	postBodyFmtr *multipart.Writer

	// token, when set, authenticates this call instead of the command's
	// token; anonymous sends no token at all (the login device flow)
	token     string
	anonymous bool

	fake     bool
	mockErr  error
	mockResp any
}

// NewDefaultEndpoint creates an Endpoint with given method
func NewDefaultEndpoint(method string) *DefaultEndpoint {
	return &DefaultEndpoint{
		method: method,
		query:  url.Values{},
		env:    environment.NewEnvStorage(),
	}
}

// PostFile sets the URL path to be called
func (e *DefaultEndpoint) PostFile(fieldName, filePath, postFilename string) (err error) {
	var (
		file *os.File
		fw   io.Writer
	)

	if file, err = os.Open(filePath); err != nil {
		return
	}

	fi, _ := file.Stat()

	if float64(fi.Size())/1024/1024 > 100 {
		err = fmt.Errorf("file size exceeds 10MB")
		return
	}

	e.initPostBody()

	if fw, err = e.postBodyFmtr.CreateFormFile(fieldName, postFilename); err != nil {
		return
	}

	if _, err = io.Copy(fw, file); err != nil {
		return
	}

	err = file.Close()

	return
}

// PostField adds a field to the request body
func (e *DefaultEndpoint) PostField(fieldName, fieldValue string) (err error) {
	e.initPostBody()

	err = e.postBodyFmtr.WriteField(fieldName, fieldValue)

	return
}

// SetPath sets the URL path to be called
func (e *DefaultEndpoint) SetPath(path string) {
	e.path = path
}

// SetRawBody sets the request body to POST
func (e *DefaultEndpoint) SetRawBody(rawBody io.Reader) {
	e.rawBody = rawBody
}

// SetContentType sets the body content type
func (e *DefaultEndpoint) SetContentType(contentType string) {
	e.contentType = contentType
}

// SetToken makes this call authenticate with token, not the command's
func (e *DefaultEndpoint) SetToken(token string) {
	e.token = token
}

// SetAnonymous makes this call without any token
func (e *DefaultEndpoint) SetAnonymous() {
	e.anonymous = true
}

// SetContext sets the context of the request: once it is done, the
// request is cancelled
func (e *DefaultEndpoint) SetContext(ctx context.Context) {
	e.ctx = ctx
}

// Body sets the URL path to be called
func (e *DefaultEndpoint) Body() url.Values {
	if e.body == nil {
		e.body = url.Values{}
	}

	return e.body
}

// StatusCode returns the latest HTTP response status code
func (e *DefaultEndpoint) StatusCode() int {
	return e.statusCode
}

// Query exposes the query string builder for setting parameters
func (e *DefaultEndpoint) Query() url.Values {
	return e.query
}

// SetResponseReceiver sets the points to use for parsing the response
func (e *DefaultEndpoint) SetResponseReceiver(r interface{}) {
	e.response = r
}

// DoCall performs the actual request against the API
func (e *DefaultEndpoint) DoCall() (err error) {
	var (
		request *http.Request
		resp    *http.Response
		raw     []byte
		body    io.Reader
		verbose = e.env.IsTrue("KOOL_VERBOSE")
	)

	if e.fake {
		// fake call
		err = e.mockErr
		if e.mockResp != nil {
			raw, _ := json.Marshal(e.mockResp)
			_ = json.Unmarshal(raw, e.response)
		}
		return
	}

	if e.postBodyFmtr != nil {
		e.SetContentType(e.postBodyFmtr.FormDataContentType())
		_ = e.postBodyFmtr.Close()
		e.SetRawBody(&e.postBodyBuff)
	}

	if e.method == "POST" || e.method == "PUT" || e.method == "PATCH" {
		if e.rawBody != nil {
			body = e.rawBody
		} else if e.body != nil {
			body = strings.NewReader(e.body.Encode())
			e.contentType = "application/x-www-form-urlencoded"
		}
	}

	reqURL := fmt.Sprintf("%s/%s?%s", apiBaseURL, e.path, e.query.Encode())

	if verbose {
		_, _ = fmt.Fprintf(verboseOutput, "[Kool.dev Cloud] Going to call: %s\n", redact.Text(reqURL))
	}

	ctx := e.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	if request, err = http.NewRequestWithContext(ctx, e.method, reqURL, body); err != nil {
		return
	}

	request.Header.Add("x-kool-cli-version", cliVersion)
	request.Header.Add("x-kool-client", detectClient(e.env))
	request.Header.Set("User-Agent", "kool/"+cliVersion)
	addTargetHeaders(request)

	if e.contentType != "" {
		request.Header.Add("Content-type", e.contentType)
	}

	if resp, err = e.doRequest(request); err != nil {
		return
	}

	request = nil
	defer func() { _ = resp.Body.Close() }()

	e.statusCode = resp.StatusCode

	if raw, err = io.ReadAll(resp.Body); err != nil {
		return
	}

	if verbose {
		_, _ = fmt.Fprintf(verboseOutput, "[Kool.dev Cloud] Got: %s\n", redact.JSON(raw))
	}

	if e.statusCode >= 400 {
		// something went wrong
		apiErr := new(ErrAPI)
		if err = json.Unmarshal(raw, apiErr); err != nil {
			if e.statusCode != http.StatusUpgradeRequired {
				err = fmt.Errorf("%v (parse error: %v)", ErrUnexpectedResponse, err)
				return
			}
			// a 426 says enough without a body: the CLI is too old
			apiErr, err = new(ErrAPI), nil
		}
		apiErr.Status = e.statusCode
		if apiErr.IsCLITooOld() {
			apiErr.cliTooOld(resp.Header.Get(MinCLIVersionHeader), cliVersion)
		}
		err = apiErr
		return
	}

	if e.statusCode == http.StatusNoContent {
		// nothing to parse, as from a DELETE
		return
	}

	if err = json.Unmarshal(raw, e.response); err != nil {
		err = fmt.Errorf("%v (parse error: %v", ErrUnexpectedResponse, err)
	}

	return
}

func (e *DefaultEndpoint) doRequest(request *http.Request) (resp *http.Response, err error) {
	request.Header.Add("Accept", "application/json")

	if !e.anonymous {
		var apiToken = e.apiToken()

		if apiToken == "" {
			err = ErrMissingToken
			return
		}

		request.Header.Add("Authorization", "Bearer "+apiToken)
	}

	resp, err = httpRequester.Do(request)

	return
}

// apiToken is the token this call sends: its own, then the command's login
// (see SetAuthToken; only to the API it was issued for), then KOOL_API_TOKEN
func (e *DefaultEndpoint) apiToken() string {
	if e.token != "" {
		return e.token
	}
	if login := loginTokenFor(apiBaseURL); login != "" {
		return login
	}
	return e.env.Get("KOOL_API_TOKEN")
}

func (e *DefaultEndpoint) initPostBody() {
	if e.postBodyFmtr == nil {
		e.postBodyFmtr = multipart.NewWriter(&e.postBodyBuff)
	}
}

func (e *DefaultEndpoint) Fake() {
	e.fake = true
}

func (e *DefaultEndpoint) MockErr(err error) {
	e.mockErr = err
}

func (e *DefaultEndpoint) MockResp(i any) {
	e.mockResp = i
}
