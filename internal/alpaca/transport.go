package alpaca

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
)

const maxAlpacaResponseSize = 4 << 20

type alpacaTransport struct {
	ctx               context.Context
	base              http.RoundTripper
	apiKey, apiSecret string
	requestID         *string
}

func (t alpacaTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	*t.requestID = ""
	if err := t.ctx.Err(); err != nil {
		return nil, err
	}
	// Keep the HTTP client's timeout context while adding caller cancellation.
	ctx, cancel := context.WithCancel(request.Context())
	stop := context.AfterFunc(t.ctx, cancel)
	cleanup := func() { stop(); cancel() }
	request = request.Clone(ctx)
	// The SDK can load OAuth from the environment. Preserve this application's
	// explicit API-key authentication even when that unrelated variable is set.
	request.Header.Del("Authorization")
	request.Header.Set("APCA-API-KEY-ID", t.apiKey)
	request.Header.Set("APCA-API-SECRET-KEY", t.apiSecret)
	request.Header.Set("Accept", "application/json")
	response, err := t.base.RoundTrip(request)
	if err != nil {
		cleanup()
		return nil, err
	}
	*t.requestID = response.Header.Get("X-Request-ID")
	// Buffer a bounded decoded body and close it here: the market-data SDK does
	// not close successful response bodies itself. This also bounds gzip output.
	defer cleanup()
	body, err := readAlpacaResponse(response)
	if err != nil {
		return nil, err
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	response.ContentLength = int64(len(body))
	response.Header.Del("Content-Length")
	return response, nil
}

func readAlpacaResponse(response *http.Response) (body []byte, err error) {
	defer func() {
		if closeErr := response.Body.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close Alpaca response: %w", closeErr))
		}
	}()
	var reader io.Reader = response.Body
	if response.Header.Get("Content-Encoding") == "gzip" {
		decoded, decodeErr := gzip.NewReader(response.Body)
		if decodeErr != nil {
			return nil, fmt.Errorf("decode Alpaca response: %w", decodeErr)
		}
		defer decoded.Close() // gzip.Reader.Close does not close the underlying body.
		reader = decoded
		response.Header.Del("Content-Encoding")
	}
	body, err = io.ReadAll(io.LimitReader(reader, maxAlpacaResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("read Alpaca response: %w", err)
	}
	if len(body) > maxAlpacaResponseSize {
		return nil, fmt.Errorf("Alpaca response exceeds %d bytes", maxAlpacaResponseSize)
	}
	return body, nil
}
