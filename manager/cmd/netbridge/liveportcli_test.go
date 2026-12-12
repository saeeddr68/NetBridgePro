package main

import "testing"

func TestLivePortCLIRequests(t *testing.T) {
	valid := [][]string{
		{"status"},
		{"ports-list"},
		{"ports-add", "18443"},
		{"ports-edit", "18443", "18444"},
		{"ports-remove", "18444"},
	}

	for _, args := range valid {
		req, err := livePortCLIRequest(args)
		if err != nil {
			t.Fatal(args, err)
		}

		if err := controlIPCValidate(req); err != nil {
			t.Fatal(args, err)
		}
	}

	invalid := [][]string{
		{},
		{"ports-add"},
		{"ports-add", "0"},
		{"ports-add", "65536"},
		{"ports-add", "abc"},
		{"ports-edit", "18443", "18443"},
		{"ports-edit", "0", "18444"},
		{"ports-remove", "-1"},
		{"status", "extra"},
		{"unknown"},
	}

	for _, args := range invalid {
		if _, err := livePortCLIRequest(args); err == nil {
			t.Fatal("invalid request accepted:", args)
		}
	}
}

func TestLivePortResponseData(t *testing.T) {
	response := controlTransportResponse{}
	data := []byte("test-response")

	ctx := controlResponseContext(
		t.Context(), &response,
	)

	if err := controlSetResponseData(ctx, data); err != nil {
		t.Fatal(err)
	}

	var result []byte

	ctx = controlWithResponseSink(
		t.Context(), &result,
	)

	if err := controlAcceptResponseData(
		ctx, response.Data,
	); err != nil {
		t.Fatal(err)
	}

	if string(result) != "test-response" {
		t.Fatal("response mismatch")
	}

	if err := controlAcceptResponseData(
		t.Context(), response.Data,
	); err == nil {
		t.Fatal("unsolicited data accepted")
	}
}
