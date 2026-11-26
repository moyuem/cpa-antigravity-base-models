package main

import (
	"encoding/json"
	"fmt"
)

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *envelopeError  `json:"error,omitempty"`
}

type envelopeError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// dispatch handles one RPC call and returns the JSON envelope plus success.
// It never panics across the C boundary.
func dispatch(method string, request []byte) (raw []byte, ok bool) {
	defer func() {
		if recovered := recover(); recovered != nil {
			raw, ok = errorEnvelope("plugin_panic", fmt.Sprint(recovered)), false
		}
	}()

	var (
		result    any
		errHandle error
	)
	switch method {
	case "plugin.register", "plugin.reconfigure":
		result, errHandle = handleRegister(request)
	case "plugin.quiesce", "plugin.shutdown":
		result = struct{}{}
	case "model.register":
		result = handleModelRegister()
	case "model.route":
		result, errHandle = handleModelRoute(request)
	case "response.intercept_after":
		result, errHandle = handleResponseIntercept(request)
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method), false
	}
	if errHandle != nil {
		return errorEnvelope("plugin_error", errHandle.Error()), false
	}
	encoded, errMarshal := json.Marshal(result)
	if errMarshal != nil {
		return errorEnvelope("plugin_error", errMarshal.Error()), false
	}
	out, errEnvelope := json.Marshal(envelope{OK: true, Result: encoded})
	if errEnvelope != nil {
		return errorEnvelope("plugin_error", errEnvelope.Error()), false
	}
	return out, true
}

func errorEnvelope(code, message string) []byte {
	raw, _ := json.Marshal(envelope{OK: false, Error: &envelopeError{Code: code, Message: message}})
	return raw
}
