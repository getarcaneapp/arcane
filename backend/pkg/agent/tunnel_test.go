package agent

import (
	"bytes"
	"io"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"google.golang.org/grpc/mem"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	tunnelpb "getarcane.dev/arcane/v3/proto/tunnel/v1"
)

func newWebSocketAgentTunnel(envID string, conn *websocket.Conn) *AgentTunnel {
	return NewAgentTunnel(AgentTunnelConfig{EnvironmentID: envID, Conn: NewWebSocketTunnelConn(conn)})
}

func muxPattern(size int, seed byte) []byte {
	pattern := make([]byte, size)
	for i := range pattern {
		pattern[i] = seed + byte(i*7)
	}
	return pattern
}

func wireBytesField(num protowire.Number, parts ...[]byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, num, protowire.BytesType), bytes.Join(parts, nil))
}

func marshalTunnelMessage(t *testing.T, msg proto.Message) []byte {
	t.Helper()
	raw, err := proto.Marshal(msg)
	require.NoError(t, err)
	return raw
}

func tunnelMessageReader[P interface {
	proto.Message
	GetMuxData() *tunnelpb.MuxData
}](raw [][]byte) func() (P, error) {
	next := 0
	return func() (P, error) {
		var zero P
		if next == len(raw) {
			return zero, io.EOF
		}
		msg := zero.ProtoReflect().New().Interface().(P)
		err := tunnelCodec.Unmarshal(mem.BufferSlice{mem.SliceBuffer(raw[next])}, msg)
		next++
		return msg, err
	}
}

func TestMuxDataCodecUnmarshalFallback(t *testing.T) {
	payload := muxPattern(muxPooledFrameMinSize, 0x5a)
	tests := []struct {
		target  proto.Message
		name    string
		raw     []byte
		wantErr bool
	}{
		{
			name: "agent register",
			raw: marshalTunnelMessage(t, tunnelpb.AgentMessage_builder{
				Register: tunnelpb.RegisterRequest_builder{
					AgentToken:   "token",
					Capabilities: []string{tunnelCapabilityMux},
				}.Build(),
			}.Build()),
			target: &tunnelpb.AgentMessage{},
		},
		{
			name: "manager register response",
			raw: marshalTunnelMessage(t, tunnelpb.ManagerMessage_builder{
				RegisterResponse: tunnelpb.RegisterResponse_builder{
					Accepted:     true,
					Capabilities: []string{tunnelCapabilityMuxGrant},
				}.Build(),
			}.Build()),
			target: &tunnelpb.ManagerMessage{},
		},
		{
			name:   "empty mux data",
			raw:    wireBytesField(muxDataPayloadField),
			target: &tunnelpb.ManagerMessage{},
		},
		{
			name: "mux data with extra inner field",
			raw: wireBytesField(
				muxDataPayloadField,
				wireBytesField(muxDataBytesField, payload),
				protowire.AppendVarint(protowire.AppendTag(nil, 2, protowire.VarintType), 7),
			),
			target: &tunnelpb.AgentMessage{},
		},
		{
			name: "message with extra outer field",
			raw: bytes.Join([][]byte{
				wireBytesField(muxDataPayloadField, wireBytesField(muxDataBytesField, payload)),
				protowire.AppendVarint(protowire.AppendTag(nil, 20, protowire.VarintType), 7),
			}, nil),
			target: &tunnelpb.ManagerMessage{},
		},
		{
			name: "mux data split across repeated data fields",
			raw: wireBytesField(
				muxDataPayloadField,
				wireBytesField(muxDataBytesField, payload[:len(payload)/2]),
				wireBytesField(muxDataBytesField, payload),
			),
			target: &tunnelpb.AgentMessage{},
		},
		{
			name:    "truncated mux data",
			raw:     wireBytesField(muxDataPayloadField, wireBytesField(muxDataBytesField, payload))[:muxPooledFrameMinSize/2],
			target:  &tunnelpb.ManagerMessage{},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.target.ProtoReflect().New().Interface()
			wantErr := proto.Unmarshal(tt.raw, want)
			err := tunnelCodec.Unmarshal(mem.BufferSlice{mem.SliceBuffer(tt.raw)}, tt.target)
			if tt.wantErr {
				require.Error(t, wantErr)
				require.Error(t, err)
				return
			}
			require.NoError(t, wantErr)
			require.NoError(t, err)
			assert.True(t, proto.Equal(want, tt.target))
			assert.NotEqual(t, muxMaxFrameSize, cap(tt.target.(interface{ GetMuxData() *tunnelpb.MuxData }).GetMuxData().GetData()))
		})
	}
}

func TestReceiveMuxDataKeepsFramesUntilRecycled(t *testing.T) {
	sizes := []int{
		muxPooledFrameMinSize,
		muxMaxFrameSize,
		muxPooledFrameMinSize - 1,
		muxMaxFrameSize,
		muxPooledFrameMinSize,
		muxMaxFrameSize,
	}
	var managerRaw, agentRaw [][]byte
	var managerWant, agentWant [][]byte
	for i, size := range sizes {
		managerWant = append(managerWant, muxPattern(size, byte(2*i+1)))
		agentWant = append(agentWant, muxPattern(size, byte(2*i+2)))
		if i%2 == 1 {
			managerRaw = append(managerRaw, marshalTunnelMessage(t, tunnelpb.ManagerMessage_builder{
				RegisterResponse: tunnelpb.RegisterResponse_builder{Accepted: true}.Build(),
			}.Build()))
			agentRaw = append(agentRaw, marshalTunnelMessage(t, tunnelpb.AgentMessage_builder{
				Register: tunnelpb.RegisterRequest_builder{AgentToken: "token"}.Build(),
			}.Build()))
		}
		managerRaw = append(managerRaw, marshalTunnelMessage(t, tunnelpb.ManagerMessage_builder{
			MuxData: tunnelpb.MuxData_builder{Data: managerWant[i]}.Build(),
		}.Build()))
		agentRaw = append(agentRaw, marshalTunnelMessage(t, tunnelpb.AgentMessage_builder{
			MuxData: tunnelpb.MuxData_builder{Data: agentWant[i]}.Build(),
		}.Build()))
	}

	managerRecv := tunnelMessageReader[*tunnelpb.ManagerMessage](managerRaw)
	agentRecv := tunnelMessageReader[*tunnelpb.AgentMessage](agentRaw)
	var managerClosed, agentClosed atomic.Bool
	var managerFrame, agentFrame, previousAgent []byte
	for i, size := range sizes {
		gotManager, err := receiveMuxData(managerRecv, &managerClosed, &managerFrame)
		require.NoError(t, err)
		require.True(t, bytes.Equal(managerWant[i], gotManager), "manager read %d decoded wrong bytes", i)
		if i > 0 {
			require.True(t, bytes.Equal(agentWant[i-1], previousAgent), "agent frame %d overwritten before it was recycled", i-1)
		}

		gotAgent, err := receiveMuxData(agentRecv, &agentClosed, &agentFrame)
		require.NoError(t, err)
		require.True(t, bytes.Equal(agentWant[i], gotAgent), "agent read %d decoded wrong bytes", i)
		require.True(t, bytes.Equal(managerWant[i], gotManager), "manager frame %d overwritten before it was recycled", i)

		assert.Equal(t, size >= muxPooledFrameMinSize, cap(gotManager) == muxMaxFrameSize)
		assert.Equal(t, size >= muxPooledFrameMinSize, cap(gotAgent) == muxMaxFrameSize)
		previousAgent = gotAgent
	}

	_, err := receiveMuxData(managerRecv, &managerClosed, &managerFrame)
	require.ErrorIs(t, err, io.EOF)
	assert.True(t, managerClosed.Load())
	assert.Nil(t, managerFrame)
	assert.False(t, agentClosed.Load())
}
