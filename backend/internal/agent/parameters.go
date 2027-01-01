package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/smithy-go"
)

const (
	maxNames       = 10 // The most that one GetParameters call accepts.
	maxAttempts    = 4
	attemptTimeout = 10 * time.Second // Includes reading the answer.
)

// parameterClient reads Parameter Store. Its region and credentials come from the environment.
type parameterClient struct{ ssm *ssm.Client }

func newParameterClient(ctx context.Context) (parameterClient, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return parameterClient{}, errors.New("the AWS configuration is not valid")
	}
	if cfg.Region == "" {
		return parameterClient{}, errors.New("AWS_REGION is not set")
	}
	return parameterClient{ssm.NewFromConfig(cfg, func(o *ssm.Options) {
		// The SDK waits between attempts with exponential backoff and jitter.
		o.RetryMaxAttempts = maxAttempts
		o.HTTPClient = awshttp.NewBuildableClient().WithTimeout(attemptTimeout)
	})}, nil
}

// get returns the decrypted value of each named parameter. A parameter that doesn't exist has no
// entry. Any other problem with one is an error.
func (c parameterClient) get(ctx context.Context, names ...string) (map[string]string, error) {
	values := map[string]string{}
	for chunk := range slices.Chunk(names, maxNames) {
		output, err := c.ssm.GetParameters(ctx, &ssm.GetParametersInput{Names: chunk, WithDecryption: aws.Bool(true)})
		if err != nil {
			if apiError, ok := errors.AsType[smithy.APIError](err); ok {
				return nil, fmt.Errorf("SSM GetParameters failed: %s", apiError.ErrorCode())
			}
			return nil, errors.New("SSM GetParameters got no usable answer: check the network and the credentials")
		}
		for _, parameter := range output.Parameters {
			values[aws.ToString(parameter.Name)] = aws.ToString(parameter.Value)
		}
		for _, name := range chunk {
			if _, ok := values[name]; !ok && !slices.Contains(output.InvalidParameters, name) {
				return nil, fmt.Errorf("SSM GetParameters didn't answer for %s", name)
			}
		}
	}
	return values, nil
}
