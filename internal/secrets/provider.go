package secrets

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// awsVariables are the variables that say which AWS identity a program has,
// with those of awsBearerPrefix.
var awsVariables = []string{
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_CREDENTIAL_EXPIRATION",
	AWSProfile, "AWS_DEFAULT_PROFILE", "AWS_SECURITY_TOKEN",
	"AWS_ROLE_ARN", "AWS_ROLE_SESSION_NAME", "AWS_WEB_IDENTITY_TOKEN_FILE",
	"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
	"AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE",
}

// awsBearerPrefix starts the variables that hold a token for one service, such
// as AWS_BEARER_TOKEN_BEDROCK. The AWS SDKs prefer it to the access keys.
const awsBearerPrefix = "AWS_BEARER_TOKEN_"

// IsAWSVariable reports whether name says which AWS identity a program has.
// The credentials of AWS_PROFILE replace every such variable in a body, and
// the aws program is run without them, so that only the profile decides.
func IsAWSVariable(name string) bool {
	return (len(name) > len(awsBearerPrefix) && SameName(name[:len(awsBearerPrefix)], awsBearerPrefix)) ||
		slices.ContainsFunc(awsVariables, func(v string) bool { return SameName(v, name) })
}

// errUnreadable is an answer that is not what the program is documented to
// print. It carries no detail: a decoder's error can quote what it read.
var errUnreadable = errors.New("the answer of the provider's program could not be read")

// program is the provider's command-line tool, and the command that signs in
// to it.
func (r Ref) program() (name, signIn string) {
	switch r.Provider {
	case ProviderAWS:
		return "aws", "aws sso login --profile " + r.Path
	case ProviderVault:
		return "vault", "vault login"
	case ProviderOp:
		return "op", "op signin"
	}
	return "gcloud", "gcloud auth login"
}

// readArgs are the arguments that make the program print the secret.
func (r Ref) readArgs() []string {
	switch r.Provider {
	case ProviderAWS:
		return []string{"configure", "export-credentials", "--profile", r.Path, "--format", "process"}
	case ProviderVault:
		return []string{"read", "-format=json", r.Path}
	case ProviderOp:
		return []string{"read", "--no-newline", r.String()}
	}
	m := gcpPath.FindStringSubmatch(r.Path)
	return []string{"secrets", "versions", "access", m[3], "--secret=" + m[2], "--project=" + m[1], "--format=json", "--quiet"}
}

// answer is what one read of a provider gave.
type answer struct {
	value  string         // op and gcp-sm
	fields map[string]any // vault
	aws    awsCredentials
	lease  *lease // nil when the secret has no end
}

type awsCredentials struct {
	Version         int
	AccessKeyID     string `json:"AccessKeyId"`
	SecretAccessKey string
	SessionToken    string
	Expiration      string
}

type vaultAnswer struct {
	LeaseID       string         `json:"lease_id"`
	LeaseDuration int64          `json:"lease_duration"`
	Renewable     bool           `json:"renewable"`
	Data          map[string]any `json:"data"`
}

// read asks the provider for the secret of ref.
func (f *Fetcher) read(ctx context.Context, ref Ref) (answer, error) {
	out, err := f.run(ctx, fetchTimeout, ref, ref.readArgs()...)
	if err != nil {
		return answer{}, err
	}
	switch ref.Provider {
	case ProviderAWS:
		return awsAnswer(ref, out)
	case ProviderVault:
		return vaultSecret(ref, out, time.Now())
	case ProviderOp:
		return answer{value: string(out)}, nil
	}
	return gcpAnswer(out)
}

func awsAnswer(ref Ref, out []byte) (answer, error) {
	var a answer
	if err := json.Unmarshal(out, &a.aws); err != nil || a.aws.Version != 1 || a.aws.AccessKeyID == "" || a.aws.SecretAccessKey == "" {
		return answer{}, errUnreadable
	}
	if a.aws.Expiration != "" {
		end, err := time.Parse(time.RFC3339, a.aws.Expiration)
		if err != nil {
			return answer{}, errUnreadable
		}
		a.lease = &lease{ref: ref, expires: end}
	}
	return a, nil
}

// env is the credentials as the variables AWS programs read.
func (c awsCredentials) env() []string {
	env := []string{"AWS_ACCESS_KEY_ID=" + c.AccessKeyID, "AWS_SECRET_ACCESS_KEY=" + c.SecretAccessKey}
	if c.SessionToken != "" {
		env = append(env, "AWS_SESSION_TOKEN="+c.SessionToken)
	}
	if c.Expiration != "" {
		env = append(env, "AWS_CREDENTIAL_EXPIRATION="+c.Expiration)
	}
	return env
}

func vaultSecret(ref Ref, out []byte, now time.Time) (answer, error) {
	v, err := decodeVault(out)
	if err != nil {
		return answer{}, err
	}
	a := answer{fields: v.Data}
	// Only an answer with an id is a lease: a key-value read can report a
	// duration that means nothing (research R10).
	if v.LeaseID != "" {
		a.lease = &lease{ref: ref, id: v.LeaseID}
		a.lease.extend(v, now)
	}
	// Version 2 of the key-value engine keeps the fields one level deeper.
	if _, ok := v.Data["metadata"].(map[string]any); ok {
		if inner, found := v.Data["data"]; found {
			// Null for a version that was deleted.
			a.fields, _ = inner.(map[string]any)
		}
	}
	return a, nil
}

func decodeVault(out []byte) (vaultAnswer, error) {
	var v vaultAnswer
	dec := json.NewDecoder(strings.NewReader(string(out)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return vaultAnswer{}, errUnreadable
	}
	return v, nil
}

// field is one field of a Vault secret as text.
func (a answer) field(name string) (string, error) {
	switch v := a.fields[name].(type) {
	case nil:
		return "", fmt.Errorf("it has no field %q", name)
	case string:
		return v, nil
	case json.Number:
		return v.String(), nil
	case bool:
		return fmt.Sprint(v), nil
	}
	return "", fmt.Errorf("its field %q is not text", name)
}

func gcpAnswer(out []byte) (answer, error) {
	var v struct {
		Payload struct {
			Data string `json:"data"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return answer{}, errUnreadable
	}
	// Either alphabet, with or without padding: the documentation names none.
	data := strings.NewReplacer("-", "+", "_", "/", "=", "").Replace(v.Payload.Data)
	value, err := base64.RawStdEncoding.DecodeString(data)
	if err != nil {
		return answer{}, errUnreadable
	}
	return answer{value: string(value)}, nil
}

// reasons are phrases the programs print when they fail, by what they mean.
// The order counts: aws says of a session that its token "does not exist",
// and gcloud says of a denied secret that "it may not exist".
var reasons = []struct {
	session bool
	text    string
	phrases []string
}{
	{session: true, phrases: []string{
		"expired", "sso token", "sso session", "reauthenticat", "not currently signed in", "not signed in",
		"no accounts configured", "missing client token", "invalid token", "active account selected",
		"refreshing your current auth tokens", "session expired",
	}},
	{text: "access was denied", phrases: []string{
		"permission denied", "permission_denied", "access denied", "accessdenied", "forbidden", "not authorized", "' denied", "code: 403",
	}},
	{text: "it was not found", phrases: []string{
		"not found", "not_found", "could not be found", "no value found", "isn't an item", "isn't a vault", "isn't a field",
		"doesn't have a field", "does not have a field", "could not find", "no item matching",
	}},
}

// explain says why the program of ref failed, from what it printed on
// standard error. None of that text is part of the result.
func explain(ref Ref, stderr string, code int) error {
	program, signIn := ref.program()
	stderr = strings.ToLower(stderr)
	for _, r := range reasons {
		for _, phrase := range r.phrases {
			if !strings.Contains(stderr, phrase) {
				continue
			}
			if r.session {
				return fmt.Errorf("the session has ended or was never started; sign in with %q", signIn)
			}
			return errors.New(r.text)
		}
	}
	return fmt.Errorf("%s failed (exit status %d)", program, code)
}
