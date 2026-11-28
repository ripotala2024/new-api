package mirror

import (
 "encoding/json"
 "errors"
)

// Internal provenance in the existing detail column, so old fact files
// and the admin schema remain readable. The raw value is needed only when
// trimming actually changed it. A null marker is distinct from empty.
func addLegacyRequestIdentity(d map[string]any,r *Row,raw string){
 switch{
 case r.legacyRequestIDNull:
  d["_self_rank_id_kind"]="null"
 case raw!=r.RequestID:
  d["_self_rank_id_kind"]="raw"
  d["_self_rank_id_raw"]=raw
 default:
  d["_self_rank_id_kind"]="exact"
 }
}

// Capture PG null before unmarshalling into the existing string field.
// Omission is a source projection failure, not an empty request ID.
func decodeSourceRow(raw []byte,kind string)(Row,error){
 var r Row
 if e:=json.Unmarshal(raw,&r);e!=nil{return r,e}
 if kind=="common"{
  var meta struct{RequestID json.RawMessage `json:"request_id"`}
  if e:=json.Unmarshal(raw,&meta);e!=nil{return r,e}
  if len(meta.RequestID)==0{return r,errors.New("source request_id missing")}
  r.legacyRequestIDNull=string(meta.RequestID)=="null"
 }
 return r,nil
}

// No assumption that legacy normalized rows can be recovered. Read explicit
// generated provenance only. The extra keys split the old normalized group
// if two distinct raw IDs collapsed into it; Portal merges as before.
const legacyRankKeys="legacy_known,legacy_id,legacy_site"
const legacyRankColumns=stateColumns+","+legacyRankKeys
const legacyKindExpr="TRY(json_extract_string(detail,'$._self_rank_id_kind'))"
const legacyRawExpr="TRY(json_extract_string(detail,'$._self_rank_id_raw'))"
const legacyKnownExpr="coalesce("+legacyKindExpr+" IN ('exact','null') OR ("+legacyKindExpr+"='raw' AND "+legacyRawExpr+" IS NOT NULL),false)"
const legacyIDExpr="CASE "+legacyKindExpr+" WHEN 'exact' THEN request_id WHEN 'raw' THEN "+legacyRawExpr+" ELSE NULL END"
const legacyProjection=legacyKnownExpr+" AS legacy_known,"+legacyIDExpr+" AS legacy_id,site AS legacy_site"
