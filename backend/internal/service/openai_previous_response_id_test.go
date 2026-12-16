package service

import "testing"

func TestClassifyOpenAIPreviousResponseIDKind(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want string
	}{
		{name: "empty", id: " ", want: OpenAIPreviousResponseIDKindEmpty},
		{name: "response_id", id: "resp_0906a621bc423a8d0169a108637ef88197b74b0e2f37ba358f", want: OpenAIPreviousResponseIDKindResponseID},
		{name: "message_id", id: "msg_123456", want: OpenAIPreviousResponseIDKindMessageID},
		{name: "item_id", id: "item_abcdef", want: OpenAIPreviousResponseIDKindMessageID},
		{name: "chatcmpl_dash_id", id: "chatcmpl-08615c3fc23a6ffd016b21db03c5b887", want: OpenAIPreviousResponseIDKindMessageID},
		{name: "chatcmpl_underscore_id", id: "chatcmpl_123456", want: OpenAIPreviousResponseIDKindMessageID},
		{name: "bare_chatcmpl_dash", id: "chatcmpl-", want: OpenAIPreviousResponseIDKindUnknown},
		{name: "unknown", id: "foo_123456", want: OpenAIPreviousResponseIDKindUnknown},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyOpenAIPreviousResponseIDKind(tc.id); got != tc.want {
				t.Fatalf("ClassifyOpenAIPreviousResponseIDKind(%q)=%q want=%q", tc.id, got, tc.want)
			}
		})
	}
}

func TestIsOpenAIPreviousResponseIDLikelyMessageID(t *testing.T) {
	if !IsOpenAIPreviousResponseIDLikelyMessageID("msg_123") {
		t.Fatal("expected msg_123 to be identified as message id")
	}
	if !IsOpenAIPreviousResponseIDLikelyMessageID("chatcmpl-08615c3fc23a6ffd") {
		t.Fatal("expected chatcmpl-* to be identified as message id")
	}
	if !IsOpenAIPreviousResponseIDLikelyMessageID("chatcmpl_123") {
		t.Fatal("expected chatcmpl_* to be identified as message id")
	}
	if IsOpenAIPreviousResponseIDLikelyMessageID("chatcmpl-") {
		t.Fatal("expected bare chatcmpl- not to be identified as message id")
	}
	if IsOpenAIPreviousResponseIDLikelyMessageID("resp_123") {
		t.Fatal("expected resp_123 not to be identified as message id")
	}
}
