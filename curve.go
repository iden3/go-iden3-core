package core

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/iden3/go-iden3-crypto/v2/bls12381"
	"github.com/iden3/go-iden3-crypto/v2/constants"
	"github.com/iden3/go-iden3-crypto/v2/poseidon"
)

// ErrUnsupportedCurve is returned by every Curve method called on the zero
// Curve{}, which is not one of the supported curves.
var ErrUnsupportedCurve = errors.New("unsupported curve")

// Curve is the scalar field that identity data lives in: the order of the
// field that Claim slots and identity states must fit in, and the Poseidon
// hash over that field. These are the only two things in this package that
// depend on the field.
//
// The set of curves is closed: BN254 and BLS12381. The zero Curve{} is not a
// supported curve, and its methods return ErrUnsupportedCurve.
//
// The identifier layout (31 bytes, 27-byte genesis, checksum) and the claim
// layout (slot positions, flags, schema hash, revocation nonce) are the same on
// every curve. Only the field bound and the hash differ.
//
// The package-level functions of the same name as a Curve method behave as the
// method of BN254.
type Curve struct {
	name string
	q    *big.Int
	hash func([]*big.Int) (*big.Int, error)
}

var (
	// BN254 is the scalar field of the BN254 curve, used by the iden3 circuits
	// by default. Q is 254 bits.
	BN254 = Curve{name: "bn254", q: constants.Q, hash: poseidon.Hash}

	// BLS12381 is the scalar field of the BLS12-381 curve, used by the iden3
	// circuits on the feat/bls12381 branch. Its order is 255 bits, wider than
	// the BN254 one, so a claim slot or an identity state can have bit 254 set.
	BLS12381 = Curve{name: "bls12381", q: bls12381.Q, hash: bls12381.Hash}
)

// String returns the name of the curve, or an empty string for the zero Curve.
func (c Curve) String() string {
	return c.name
}

func (c Curve) check() error {
	if c.q == nil || c.hash == nil {
		return ErrUnsupportedCurve
	}
	return nil
}

// inField reports whether i is in [0, order). It panics on a nil i, as the
// check it replaces did.
func (c Curve) inField(i *big.Int) bool {
	return i.Sign() >= 0 && i.Cmp(c.q) < 0
}

func (c Curve) fieldIntToBytes(in *big.Int) ([]byte, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	if !c.inField(in) {
		return nil, ErrDataOverflow
	}
	return intToBytes(in), nil
}

func (c Curve) fieldBytesToInt(in []byte) (*big.Int, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	i := bytesToInt(in)
	if !c.inField(i) {
		return nil, ErrDataOverflow
	}
	return i, nil
}

// NewElemBytesFromInt creates new ElemBytes from *big.Int.
// Returns error ErrDataOverflow if value is too large to fill the curve's
// field.
func (c Curve) NewElemBytesFromInt(i *big.Int) (ElemBytes, error) {
	val, err := c.fieldIntToBytes(i)
	if err != nil {
		return ElemBytes{}, err
	}
	var s ElemBytes
	copy(s[:], val)
	return s, nil
}

// setInt sets el to the little-endian value, if it fits in the curve's field.
func (c Curve) setInt(el *ElemBytes, value *big.Int) error {
	val, err := c.fieldIntToBytes(value)
	if err != nil {
		return err
	}
	copy((*el)[:], val)
	memset((*el)[len(val):], 0)
	return nil
}

func (c Curve) setSlotInt(slot *ElemBytes, value *big.Int, slotName SlotName) error {
	if value == nil {
		value = big.NewInt(0)
	}

	err := c.setInt(slot, value)
	if err == ErrDataOverflow {
		return ErrSlotOverflow{slotName}
	}
	return err
}

// SetIndexDataInts sets data to index slots A & B of the claim.
// Returns ErrSlotOverflow if slotA or slotB value do not fit in the curve's
// field.
func (c Curve) SetIndexDataInts(cl *Claim, slotA, slotB *big.Int) error {
	err := c.setSlotInt(&cl.index[2], slotA, SlotNameIndexA)
	if err != nil {
		return err
	}
	return c.setSlotInt(&cl.index[3], slotB, SlotNameIndexB)
}

// SetValueDataInts sets data to value slots A & B of the claim.
// Returns ErrSlotOverflow if slotA or slotB value do not fit in the curve's
// field.
func (c Curve) SetValueDataInts(cl *Claim, slotA, slotB *big.Int) error {
	err := c.setSlotInt(&cl.value[2], slotA, SlotNameValueA)
	if err != nil {
		return err
	}
	return c.setSlotInt(&cl.value[3], slotB, SlotNameValueB)
}

// NewClaimFromBigInts creates new Claim from bigInts, each of which must fit in
// the curve's field.
func (c Curve) NewClaimFromBigInts(raw [8]*big.Int) (*Claim, error) {
	var cl Claim
	for i := 0; i < 4; i++ {
		err := c.setInt(&cl.index[i], raw[i])
		if err != nil {
			return nil, err
		}
		err = c.setInt(&cl.value[i], raw[i+4])
		if err != nil {
			return nil, err
		}
	}
	return &cl, nil
}

// SetIndexMerklizedRoot sets merklized root to the index of the claim. Removes
// root from value[2] if any. The (*Claim).SetIndexMerklizedRoot method does the
// same for BN254.
// Returns ErrSlotOverflow if r does not fit in the curve's field. As with the
// method, the flag is already set and value[2] already cleared by then.
func (c Curve) SetIndexMerklizedRoot(cl *Claim, r *big.Int) error {
	if err := c.check(); err != nil {
		return err
	}
	cl.resetValueMerklizedRoot()
	cl.setFlagMerklized(MerklizedRootPositionIndex)
	return c.setSlotInt(&cl.index[2], r, SlotNameIndexA)
}

// SetValueMerklizedRoot sets merklized root to the value of the claim. Removes
// root from index[2] if any. The (*Claim).SetValueMerklizedRoot method does the
// same for BN254.
// Returns ErrSlotOverflow if r does not fit in the curve's field. As with the
// method, the flag is already set and index[2] already cleared by then.
func (c Curve) SetValueMerklizedRoot(cl *Claim, r *big.Int) error {
	if err := c.check(); err != nil {
		return err
	}
	cl.resetIndexMerklizedRoot()
	cl.setFlagMerklized(MerklizedRootPositionValue)
	return c.setSlotInt(&cl.value[2], r, SlotNameValueA)
}

// ClaimFromBinary creates a Claim from the binary form that
// Claim.MarshalBinary returns, each slot of which must fit in the curve's
// field. The (*Claim).UnmarshalBinary method does the same for BN254.
func (c Curve) ClaimFromBinary(data []byte) (*Claim, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	var cl Claim
	if err := c.unmarshalBinary(&cl, data); err != nil {
		return nil, err
	}
	return &cl, nil
}

// ClaimFromHex creates a Claim from the hex form that Claim.Hex returns, each
// slot of which must fit in the curve's field. The (*Claim).FromHex method does
// the same for BN254.
func (c Curve) ClaimFromHex(hexStr string) (*Claim, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	var cl Claim
	if err := c.unmarshalHex(&cl, hexStr); err != nil {
		return nil, err
	}
	return &cl, nil
}

// ClaimFromJSON creates a Claim from the JSON form that Claim.MarshalJSON
// returns, each slot of which must fit in the curve's field. The
// (*Claim).UnmarshalJSON method does the same for BN254.
func (c Curve) ClaimFromJSON(in []byte) (*Claim, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	var cl Claim
	if err := c.unmarshalJSON(&cl, in); err != nil {
		return nil, err
	}
	return &cl, nil
}

// unmarshalBinary, unmarshalHex and unmarshalJSON are the bodies behind both the
// (*Claim) decoders, which run them on BN254, and the Curve.ClaimFrom*
// constructors. Like the decoders they write into cl as they go, so cl is
// partly written on error.

func (c Curve) unmarshalBinary(cl *Claim, data []byte) error {
	wantLen := len(cl.index)*len(cl.index[0]) + len(cl.value)*len(cl.value[0])
	if len(data) != wantLen {
		return errors.New("unexpected length of input data")
	}

	offset := 0
	for i := range cl.index {
		copy(cl.index[i][:], data[offset:])
		offset += len(cl.index[i])
		_, err := c.fieldBytesToInt(cl.index[i][:])
		if err != nil {
			return fmt.Errorf("can't set index slot #%v: %w", i, err)
		}
	}
	for i := range cl.value {
		copy(cl.value[i][:], data[offset:])
		offset += len(cl.value[i])
		_, err := c.fieldBytesToInt(cl.value[i][:])
		if err != nil {
			return fmt.Errorf("can't set value slot #%v: %w", i, err)
		}
	}

	return nil
}

func (c Curve) unmarshalHex(cl *Claim, hexStr string) error {
	data, err := hex.DecodeString(hexStr)
	if err != nil {
		return err
	}
	return c.unmarshalBinary(cl, data)
}

func (c Curve) unmarshalJSON(cl *Claim, in []byte) error {
	var sVals []string
	err := json.Unmarshal(in, &sVals)
	if err != nil {
		return err
	}

	if len(sVals) != len(cl.index)+len(cl.value) {
		return errors.New("invalid number of claim's slots")
	}

	var (
		intVal *big.Int
		ok     bool
	)

	for i := 0; i < len(cl.index); i++ {
		intVal, ok = new(big.Int).SetString(sVals[i], 10)
		if !ok {
			return fmt.Errorf("can't parse int for index field #%v", i)
		}
		err = c.setInt(&cl.index[i], intVal)
		if err != nil {
			return fmt.Errorf("can't set index field #%v: %w", i, err)
		}
	}

	for i := 0; i < len(cl.value); i++ {
		intVal, ok = new(big.Int).SetString(sVals[i+len(cl.index)], 10)
		if !ok {
			return fmt.Errorf("can't parse int for value field #%v", i)
		}
		err = c.setInt(&cl.value[i], intVal)
		if err != nil {
			return fmt.Errorf("can't set value field #%v: %w", i, err)
		}
	}

	return nil
}

// HIndex calculates the hash of the Index of the Claim with the curve's
// Poseidon.
func (c Curve) HIndex(cl *Claim) (*big.Int, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	return c.hash(ElemBytesToInts(cl.index[:]))
}

// HValue calculates the hash of the Value of the Claim with the curve's
// Poseidon.
func (c Curve) HValue(cl *Claim) (*big.Int, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	return c.hash(ElemBytesToInts(cl.value[:]))
}

// HiHv returns the HIndex and HValue of the Claim.
func (c Curve) HiHv(cl *Claim) (*big.Int, *big.Int, error) {
	hi, err := c.HIndex(cl)
	if err != nil {
		return nil, nil, err
	}
	hv, err := c.HValue(cl)
	if err != nil {
		return nil, nil, err
	}

	return hi, hv, nil
}

// ProfileID calculates the Profile ID from the Identity and profile nonce. If
// nonce is empty or zero ID is returned.
func (c Curve) ProfileID(id ID, nonce *big.Int) (ID, error) {
	if err := c.check(); err != nil {
		return ID{}, err
	}

	if nonce == nil || big.NewInt(0).Cmp(nonce) == 0 {
		return id, nil
	}

	hash, err := c.hash([]*big.Int{id.BigInt(), nonce})
	if err != nil {
		return ID{}, err
	}

	typ, _, _, err := DecomposeID(id)
	if err != nil {
		return ID{}, err
	}

	var genesis [genesisLn]byte
	copy(genesis[:], firstNBytes(hash, genesisLn))
	return NewID(typ, genesis), nil
}

// NewIDFromIdenState calculates the genesis ID from an Identity State.
// Returns ErrDataOverflow if the state does not fit in the curve's field.
func (c Curve) NewIDFromIdenState(typ [2]byte, state *big.Int) (*ID, error) {
	var idGenesisBytes [genesisLn]byte

	idenStateData, err := c.NewElemBytesFromInt(state)
	if err != nil {
		return nil, err
	}

	// we take last 27 bytes, because of swapped endianness
	copy(idGenesisBytes[:], idenStateData[len(idenStateData)-genesisLn:])
	id := NewID(typ, idGenesisBytes)
	return &id, nil
}

// IdenState calculates the Identity State from the Claims Tree Root,
// Revocation Tree Root and Roots Tree Root, with the curve's Poseidon.
func (c Curve) IdenState(clr, rer, ror *big.Int) (*big.Int, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	return c.hash([]*big.Int{clr, rer, ror})
}

// CheckGenesisStateID check if the state is genesis for the id.
func (c Curve) CheckGenesisStateID(id, state *big.Int) (bool, error) {
	if err := c.check(); err != nil {
		return false, err
	}
	userID, err := IDFromInt(id)
	if err != nil {
		return false, err
	}
	identifier, err := c.NewIDFromIdenState(userID.Type(), state)
	if err != nil {
		return false, err
	}

	return id.Cmp(identifier.BigInt()) == 0, nil
}
