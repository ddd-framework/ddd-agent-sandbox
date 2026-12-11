package main

import (
	"encoding/binary"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// linkMessage encodes one RTM_NEWLINK message of a dump: header, ifinfomsg, IFLA_IFNAME.
func linkMessage(index int32, name string, flags uint32) []byte {
	nameAttribute := make([]byte, unix.SizeofRtAttr+len(name)+1)
	binary.NativeEndian.PutUint16(nameAttribute[0:2], uint16(len(nameAttribute)))
	binary.NativeEndian.PutUint16(nameAttribute[2:4], unix.IFLA_IFNAME)
	copy(nameAttribute[unix.SizeofRtAttr:], name)
	for len(nameAttribute)%4 != 0 {
		nameAttribute = append(nameAttribute, 0)
	}
	message := make([]byte, unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg, unix.NLMSG_HDRLEN+unix.SizeofIfInfomsg+len(nameAttribute))
	message = append(message, nameAttribute...)
	binary.NativeEndian.PutUint32(message[0:4], uint32(len(message)))
	binary.NativeEndian.PutUint16(message[4:6], unix.RTM_NEWLINK)
	binary.NativeEndian.PutUint32(message[unix.NLMSG_HDRLEN+4:], uint32(index))
	binary.NativeEndian.PutUint32(message[unix.NLMSG_HDRLEN+8:], flags)
	return message
}

func doneMessage() []byte {
	message := make([]byte, unix.NLMSG_HDRLEN+4)
	binary.NativeEndian.PutUint32(message[0:4], uint32(len(message)))
	binary.NativeEndian.PutUint16(message[4:6], unix.NLMSG_DONE)
	return message
}

func TestLoopbackParsesTheLinkDump(t *testing.T) {
	dump := append(linkMessage(1, "lo", unix.IFF_UP|unix.IFF_LOOPBACK|unix.IFF_RUNNING), doneMessage()...)
	links, err := parseLinkMessages(dump)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].name != "lo" || links[0].index != 1 || links[0].flags&unix.IFF_UP == 0 {
		t.Fatalf("links: %+v", links)
	}
	loopback, err := findOnlyLoopbackLink(links)
	if err != nil || loopback.index != 1 {
		t.Fatalf("lo: %+v, %v", loopback, err)
	}
}

// A namespace with another link, or without lo (runsc --network=host), fails closed and names the minimum release.
func TestLoopbackRefusesANamespaceThatIsNotLoopbackOnly(t *testing.T) {
	cases := map[string]struct {
		links []sessionLink
		want  string
	}{
		"another link": {[]sessionLink{{1, "lo", unix.IFF_UP}, {2, "eth0", unix.IFF_UP}}, "links other than lo (eth0)"},
		"no lo":        {nil, "has no lo"},
	}
	for name, testCase := range cases {
		_, err := findOnlyLoopbackLink(testCase.links)
		if err == nil || !strings.Contains(err.Error(), testCase.want) || !strings.Contains(err.Error(), gvisorMinimumRelease) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestLoopbackSetLinkUpRequest(t *testing.T) {
	request := buildSetLinkUpRequest(7, 1)
	messages, err := syscall.ParseNetlinkMessage(request)
	if err != nil || len(messages) != 1 {
		t.Fatalf("request: %v %d", err, len(messages))
	}
	header := messages[0].Header
	if header.Type != unix.RTM_NEWLINK || header.Flags != unix.NLM_F_REQUEST|unix.NLM_F_ACK || header.Seq != 1 {
		t.Fatalf("header: %+v", header)
	}
	info := messages[0].Data
	if index := binary.NativeEndian.Uint32(info[4:8]); index != 7 {
		t.Fatalf("index %d", index)
	}
	if flags, change := binary.NativeEndian.Uint32(info[8:12]), binary.NativeEndian.Uint32(info[12:16]); flags != unix.IFF_UP || change != unix.IFF_UP {
		t.Fatalf("flags %#x change %#x: only IFF_UP may change", flags, change)
	}
}

func TestLoopbackNetlinkErrorOfAnAnswer(t *testing.T) {
	acknowledgement := make([]byte, 4)
	if err := netlinkErrorOf(acknowledgement); err != nil {
		t.Fatalf("acknowledgement: %v", err)
	}
	refusal := make([]byte, 4)
	code := -int32(unix.EOPNOTSUPP)
	binary.NativeEndian.PutUint32(refusal, uint32(code))
	if err := netlinkErrorOf(refusal); err != syscall.Errno(unix.EOPNOTSUPP) {
		t.Fatalf("refusal: %v", err)
	}
}
