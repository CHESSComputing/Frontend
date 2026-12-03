package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	srvConfig "github.com/CHESSComputing/golib/config"
	srvDoi "github.com/CHESSComputing/golib/doi"
	services "github.com/CHESSComputing/golib/services"
)

// pointers to various doi providers
var zenodoDoi *srvDoi.ZenodoProvider
var mcDoi *srvDoi.MCProvider
var dataciteDoi *srvDoi.DataciteProvider

func getMetaData(user, did string) (map[string]any, error) {
	var rec map[string]any
	token, err := newToken(user, "read")
	if err != nil {
		return rec, fmt.Errorf("[Frontend.main.getMetaData] newToken error: %w", err)
	}
	_httpReadRequest.Token = token
	query := fmt.Sprintf("{\"did\": \"%s\"}", did)
	srec := services.ServiceRequest{
		Client:       "foxden-doi",
		ServiceQuery: services.ServiceQuery{Query: query, Idx: 0, Limit: -1},
	}

	data, err := json.Marshal(srec)
	rurl := fmt.Sprintf("%s/search", srvConfig.Config.Services.MetaDataURL)
	resp, err := _httpReadRequest.Post(rurl, "application/json", bytes.NewBuffer(data))
	if err != nil {
		return rec, fmt.Errorf("[Frontend.main.getMetaData] _httpReadRequest.Post error: %w", err)
	}
	defer resp.Body.Close()
	data, err = io.ReadAll(resp.Body)
	if err != nil {
		return rec, fmt.Errorf("[Frontend.main.getMetaData] io.ReadAll error: %w", err)
	}
	var records []map[string]any
	err = json.Unmarshal(data, &records)
	if err != nil {
		return rec, fmt.Errorf("[Frontend.main.getMetaData] json.Unmarshal error: %w", err)
	}
	if len(records) != 1 {
		return rec, errors.New("wrong number of records")
	}
	rec = records[0]
	return rec, nil
}

// helper function to publish did with given provider
func publishDataset(authors []string, user, provider, did, description, license string, parents []string, doiPublic bool, mcprojectname string) (string, string, error) {

	// get meta-data record associated with did
	record, err := getMetaData(user, did)
	if err != nil {
		return "", "", fmt.Errorf("[Frontend.main.publishDataset] getMetaData error: %w", err)
	}
	if len(parents) > 0 {
		record["doi_parents_dids"] = parents
	}
	info, ok := LicenseMap[license]
	if !ok {
		return "", "", fmt.Errorf("[Frontend.main.publishDataset] unable to get license error: %w", err)
	}
	record["license"] = license
	record["license_name"] = info.Name
	record["license_uri"] = info.URI

	if val, ok := record["doi"]; ok {
		if fmt.Sprintf("%v", val) != "" {
			msg := fmt.Sprintf("Record with did=%s has already DOI: %s", did, val)
			return "", "", errors.New(msg)
		}
	}
	p := strings.ToLower(provider)
	var doi, doiLink string
	if p == "zenodo" {
		if zenodoDoi == nil {
			zenodoDoi = &srvDoi.ZenodoProvider{Verbose: srvConfig.Config.Frontend.WebServer.Verbose}
		}
		zenodoDoi.Init()
		doi, doiLink, err = zenodoDoi.Publish(authors, did, description, record, doiPublic)
	} else if p == "materialscommons" {
		if mcDoi == nil {
			mcDoi = &srvDoi.MCProvider{
				ProjectName: mcprojectname,
				Verbose:     srvConfig.Config.Frontend.WebServer.Verbose,
			}
		}
		mcDoi.Init()
		doi, doiLink, err = mcDoi.Publish(authors, did, description, record, doiPublic)
	} else if p == "datacite" {
		if dataciteDoi == nil {
			dataciteDoi = &srvDoi.DataciteProvider{Verbose: srvConfig.Config.Frontend.WebServer.Verbose}
		}
		dataciteDoi.Init()
		doi, doiLink, err = dataciteDoi.Publish(authors, did, description, record, doiPublic)
	} else {
		msg := fmt.Sprintf("Provider '%s' is not supported", provider)
		err = errors.New(msg)
	}
	if err != nil {
		log.Printf("ERROR: unable to publish did=%s provider=%s error=%v", did, p, err)
		return doi, doiLink, fmt.Errorf("[Frontend.main.publishDataset] error: %w", err)
	}
	return doi, doiLink, nil
}

// helper function to update DOI information in FOXDEN MetaData service
func updateMetaDataDOI(user, did, schema, license, doiProvider, doi, doiLink string, doiPublic bool, doiAccessMetadata string, doiParents []string) error {
	var err error

	if strings.Contains(schema, ",") {
		msg := fmt.Sprintf("unsupported did=%s with multiple schemas %s for MetaData update", did, schema)
		return errors.New(msg)
	}

	// fetch records matching our did
	_httpReadRequest.GetToken()
	rurl := fmt.Sprintf("%s/record?did=%s", srvConfig.Config.Services.MetaDataURL, did)
	resp, err := _httpReadRequest.Get(rurl)
	defer resp.Body.Close()
	if err != nil {
		log.Println("ERROR: unable to GET to MetaData service, error", err)
		return fmt.Errorf("[Frontend.main.updateMetaDataDOI] _httpReadRequest.Get error: %w", err)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Println("ERROR: unable to read response body, error", err)
		return fmt.Errorf("[Frontend.main.updateMetaDataDOI] io.ReadAll error: %w", err)
	}
	var records []map[string]any
	err = json.Unmarshal(data, &records)
	if err != nil {
		log.Println("ERROR: unable to unmarshal service response, error", err)
		return fmt.Errorf("[Frontend.main.updateMetaDataDOI] json.Unmarshal error: %w", err)
	}

	// for all matching records perform update
	for _, rec := range records {
		// drop _id as it does not belong to the meta-data schema
		delete(rec, "_id")
		// and add doi attributes
		_doi, ok := rec["doi"]
		if _doi == "" || !ok {
			rec["doi"] = doi
		}
		_doiLink, ok := rec["doi_url"]
		if _doiLink == "" || !ok {
			rec["doi_url"] = doiLink
		}
		rec["doi_user"] = user
		rec["doi_public"] = doiPublic
		rec["doi_provider"] = doiProvider
		rec["doi_created_at"] = time.Now().Format(time.RFC3339)
		if len(doiParents) > 0 {
			rec["doi_parents_dids"] = doiParents
		} else {
			rec["doi_parents_dids"] = []string{}
		}
		if doiAccessMetadata == "on" {
			rec["doi_access_metadata"] = true
		} else if doiAccessMetadata == "preserve" {
			// do nothing as in case when we make DOI public
		} else {
			rec["doi_access_metadata"] = false
		}
		// if we run our own DOI Service we need to use our permanent doiLink
		if srvConfig.Config.DOIServiceURL != "" {
			foxdenDoiLink := fmt.Sprintf("%s/dois/%s", srvConfig.Config.DOIServiceURL, doi)
			rec["doi_foxden_url"] = foxdenDoiLink
		}
		if license != "" {
			if info, ok := LicenseMap[license]; ok {
				rec["license"] = license
				rec["license_name"] = info.Name
				rec["license_uri"] = info.URI
			}
		}

		// create meta-data record for update
		mrec := services.MetaRecord{Schema: schema, Record: rec}

		// prepare http writer
		_httpWriteRequest.GetUserToken(user)

		// place request to MetaData service to update record with doi info
		rurl := fmt.Sprintf("%s", srvConfig.Config.Services.MetaDataURL)
		data, err := json.Marshal(mrec)
		if err != nil {
			log.Println("ERROR: unable to marshal meta-data record, error", err)
			return fmt.Errorf("[Frontend.main.updateMetaDataDOI] json.Marshal error: %w", err)
		}
		resp, err := _httpWriteRequest.Put(rurl, "application/json", bytes.NewBuffer(data))
		if err != nil {
			log.Println("ERROR: unable to POST to MetaData service, error", err)
			return fmt.Errorf("[Frontend.main.updateMetaDataDOI] _httpWriteRequest.Put error: %w", err)
		}
		defer resp.Body.Close()
		data, err = io.ReadAll(resp.Body)
		if err != nil {
			log.Println("ERROR: unable to read response body, error", err)
			return fmt.Errorf("[Frontend.main.updateMetaDataDOI] io.ReadAll error: %w", err)
		}

		var sresp services.ServiceResponse
		err = json.Unmarshal(data, &sresp)
		if err != nil {
			log.Println("ERROR: unable to unmarshal service response, error", err)
			return fmt.Errorf("[Frontend.main.updateMetaDataDOI] json.Unmarshal error: %w", err)
		}
		if sresp.SrvCode != 0 || sresp.HttpCode != http.StatusOK {
			return errors.New(sresp.String())
		}
	}
	return nil
}

// helper function to make DOI public for given provider
func makePublic(doi, provider string) error {
	var err error
	p := strings.ToLower(provider)
	if p == "zenodo" {
		if zenodoDoi == nil {
			zenodoDoi = &srvDoi.ZenodoProvider{Verbose: srvConfig.Config.Frontend.WebServer.Verbose}
		}
		zenodoDoi.Init()
		err = zenodoDoi.MakePublic(doi)
	} else if p == "materialscommons" {
		if mcDoi == nil {
			mcDoi = &srvDoi.MCProvider{Verbose: srvConfig.Config.Frontend.WebServer.Verbose}
		}
		mcDoi.Init()
		err = mcDoi.MakePublic(doi)
	} else if p == "datacite" {
		if dataciteDoi == nil {
			dataciteDoi = &srvDoi.DataciteProvider{Verbose: srvConfig.Config.Frontend.WebServer.Verbose}
		}
		dataciteDoi.Init()
		err = dataciteDoi.MakePublic(doi)
	} else {
		msg := fmt.Sprintf("Provider '%s' is not supported", provider)
		err = errors.New(msg)
	}
	if err != nil {
		return fmt.Errorf("[Frontend.main.makePublic] error: %w", err)
	}
	return nil
}
