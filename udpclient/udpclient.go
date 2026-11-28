package udpclient

import (
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
	"time"
)

type UDPClient struct {
	name string

	c     *net.UDPConn
	addr  *net.UDPAddr
	laddr *net.UDPAddr

	muteLog bool

	isConnected bool
	isClosed    bool

	stateLock sync.Mutex
	seqLock   sync.Mutex
}

func NewUDPClient(name string) *UDPClient {
	return &UDPClient{
		name: name,
	}
}

func MakeUDPClient(name string, c *UDPClient) *UDPClient {
	c.name = name
	return c
}

func (c *UDPClient) IsClosed() bool {
	c.stateLock.Lock()
	defer c.stateLock.Unlock()
	return c.isClosed
}

func (c *UDPClient) connection() *net.UDPConn {
	c.stateLock.Lock()
	defer c.stateLock.Unlock()
	return c.c
}

func (c *UDPClient) MuteLog(muted bool) {
	c.muteLog = muted
}

func (c *UDPClient) Address() *net.UDPAddr { return c.addr }

func (c *UDPClient) WriteWithDeadline(m []byte, deadline time.Time) (err error) {
	conn := c.connection()
	if conn == nil {
		return net.ErrClosed
	}

	err = conn.SetWriteDeadline(deadline)
	if err != nil {
		return
	}

	_, err = conn.Write(m)
	if err != nil {
		if isTimeoutError(err) {
			_ = c.Close()
		}
		if errors.Is(err, net.ErrClosed) {
			_ = c.Close()
		}
		return
	}
	return
}

func (c *UDPClient) ReadWithDeadline(deadline time.Time) (b []byte, err error) {
	conn := c.connection()
	if conn == nil {
		return nil, net.ErrClosed
	}

	// wait for a packet from UDP socket:
	err = conn.SetReadDeadline(deadline)
	if err != nil {
		return
	}

	var n int
	b = make([]byte, 65536)
	n, _, err = conn.ReadFromUDP(b)
	if err != nil {
		b = nil
		if isTimeoutError(err) {
			_ = c.Close()
		}
		if errors.Is(err, net.ErrClosed) {
			_ = c.Close()
		}
		return
	}

	b = b[:n]
	return
}

func (c *UDPClient) WriteThenRead(m []byte, deadline time.Time) (rsp []byte, err error) {
	// hold a lock so we're guaranteed write->read consistency:
	c.seqLock.Lock()
	defer c.seqLock.Unlock()

	err = c.WriteWithDeadline(m, deadline)
	if err != nil {
		return
	}
	rsp, err = c.ReadWithDeadline(deadline)
	if err != nil {
		return
	}
	return
}

func (c *UDPClient) Lock() {
	//fmt.Printf("%s lock\n", c.name)
	c.seqLock.Lock()
}
func (c *UDPClient) Unlock() {
	//fmt.Printf("%s unlock\n", c.name)
	c.seqLock.Unlock()
}

func (c *UDPClient) SetReadDeadline(t time.Time) error {
	conn := c.connection()
	if conn == nil {
		return net.ErrClosed
	}
	return conn.SetReadDeadline(t)
}
func (c *UDPClient) SetWriteDeadline(t time.Time) error {
	conn := c.connection()
	if conn == nil {
		return net.ErrClosed
	}
	return conn.SetWriteDeadline(t)
}

func (c *UDPClient) IsConnected() bool {
	c.stateLock.Lock()
	defer c.stateLock.Unlock()
	return c.isConnected
}

func (c *UDPClient) log(fmt string, args ...interface{}) {
	if c.muteLog {
		return
	}
	log.Printf(fmt, args...)
}

func (c *UDPClient) LocalAddr() *net.UDPAddr {
	conn := c.connection()
	if conn == nil {
		return nil
	}
	return conn.LocalAddr().(*net.UDPAddr)
}

func (c *UDPClient) RemoteAddr() *net.UDPAddr {
	conn := c.connection()
	if conn == nil {
		return nil
	}
	return conn.RemoteAddr().(*net.UDPAddr)
}

func (c *UDPClient) SetLocalAddr(addr *net.UDPAddr) {
	c.laddr = addr
}

func (c *UDPClient) Connect(addr *net.UDPAddr) (err error) {
	c.log("%s: connect to server '%s'\n", c.name, addr)

	c.stateLock.Lock()
	defer c.stateLock.Unlock()

	if c.isConnected {
		return fmt.Errorf("%s: already connected", c.name)
	}

	c.addr = addr

	c.c, err = net.DialUDP("udp", c.laddr, addr)
	if err != nil {
		return
	}

	c.isConnected = true
	c.log("%s: connected to server '%s'\n", c.name, addr)

	return
}

func (c *UDPClient) Disconnect() {
	c.log("%s: disconnect from server '%s'\n", c.name, c.addr)

	if !c.IsConnected() {
		return
	}

	// close the underlying connection:
	err := c.Close()
	if err != nil {
		c.log("%s: close: %v\n", c.name, err)
	}

	c.log("%s: disconnected from server '%s'\n", c.name, c.addr)
}

func (c *UDPClient) Close() (err error) {
	c.stateLock.Lock()
	defer c.stateLock.Unlock()

	if !c.isConnected {
		return
	}

	if c.c != nil {
		err = c.c.Close()
	}

	c.isClosed = true
	c.isConnected = false
	c.c = nil
	return
}

func isTimeoutError(err error) bool {
	e, ok := err.(net.Error)
	return ok && e.Timeout()
}
