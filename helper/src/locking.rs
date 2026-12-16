use anyhow::{Context, Result, ensure};
use rattler_conda_types::{GenericVirtualPackage, MatchSpec, Matches, RepoDataRecord, Subdir};
use rattler_lock::{CondaPackageData, DEFAULT_ENVIRONMENT_NAME, LockFile, PlatformData};
use std::collections::BTreeSet;

pub fn assumptions(platform: Subdir) -> Result<Vec<GenericVirtualPackage>> {
    let values = match platform.to_string().as_str() {
        "linux-64" => vec![
            "__archspec=1=x86_64",
            "__glibc=2.17=0",
            "__linux=4.18=0",
            "__unix=0=0",
        ],
        "linux-aarch64" => vec![
            "__archspec=1=aarch64",
            "__glibc=2.17=0",
            "__linux=4.18=0",
            "__unix=0=0",
        ],
        "osx-64" => vec!["__archspec=1=x86_64", "__osx=11=0", "__unix=0=0"],
        "osx-arm64" => vec!["__archspec=1=arm64", "__osx=11=0", "__unix=0=0"],
        "win-64" => vec!["__archspec=1=x86_64", "__win=10=0"],
        _ => anyhow::bail!("unsupported lock target"),
    };
    Ok(serde_json::from_value(serde_json::json!(values))?)
}

fn render(platform: Subdir, records: &[RepoDataRecord]) -> Result<String> {
    let target = platform.to_string();
    let mut builder = LockFile::builder().add_platform(PlatformData {
        name: target.as_str().try_into()?,
        subdir: platform,
        virtual_packages: assumptions(platform)?
            .iter()
            .map(ToString::to_string)
            .collect(),
    })?;
    for record in records {
        builder.add_conda_package(
            DEFAULT_ENVIRONMENT_NAME,
            &target,
            CondaPackageData::from(record.clone()),
        )?;
    }
    Ok(builder.finish().render_to_string()?)
}

fn sorted(mut records: Vec<RepoDataRecord>) -> Vec<RepoDataRecord> {
    records.sort_by(|a, b| {
        a.package_record
            .name
            .as_normalized()
            .cmp(b.package_record.name.as_normalized())
    });
    records
}

pub fn encode(platform: Subdir, records: Vec<RepoDataRecord>) -> Result<String> {
    let records = sorted(records);
    let text = render(platform, &records)?;
    // v7 infers optional arch/platform metadata from the subdir. Permit
    // only those absent fields to be populated; every supplied field must survive.
    let mut decoded = decode(platform, &text)?;
    for (actual, expected) in decoded.iter_mut().zip(&records) {
        // Lockfile timestamps use milliseconds. Repodata may encode the
        // identical instant in seconds; preserve comparison of the instant.
        if let (Some(a), Some(b)) = (
            &actual.package_record.timestamp,
            &expected.package_record.timestamp,
        ) && a.timestamp_millis() == b.timestamp_millis()
        {
            actual.package_record.timestamp = expected.package_record.timestamp.clone();
        }
        if expected.package_record.arch.is_none() {
            actual.package_record.arch = None;
        }
        if expected.package_record.platform.is_none() {
            actual.package_record.platform = None;
        }
    }
    ensure!(decoded == records, "lossy lock conversion");
    Ok(text)
}

pub fn decode(platform: Subdir, text: &str) -> Result<Vec<RepoDataRecord>> {
    let lock = LockFile::from_str_with_base_directory(text, None)?;
    let env = lock.default_environment().context("missing environment")?;
    let p = lock
        .platform(&platform.to_string())
        .context("wrong lock target")?;
    let mut records = Vec::new();
    let mut names = BTreeSet::new();
    for package in env.packages(p).context("missing target")? {
        let record = RepoDataRecord::try_from(
            package
                .as_binary_conda()
                .context("expected binary Conda package")?,
        )?;
        let pkg = &record.package_record;
        ensure!(
            names.insert(pkg.name.clone()) && pkg.sha256.is_some(),
            "duplicate or unhashed package"
        );
        ensure!(
            pkg.subdir == platform.to_string() || pkg.subdir == "noarch",
            "foreign record"
        );
        records.push(record);
    }
    let records = sorted(records);
    ensure!(
        !records.is_empty() && render(platform, &records)? == text,
        "noncanonical lock or changed virtual packages"
    );
    Ok(records)
}

// Walk the selected closure without consulting a solver or a repository.
pub fn validate(
    records: &[RepoDataRecord],
    roots: &[MatchSpec],
    virtuals: &[GenericVirtualPackage],
) -> Result<()> {
    let mut pending = roots.to_vec();
    let mut visited = BTreeSet::new();
    while let Some(spec) = pending.pop() {
        if virtuals.iter().any(|v| spec.matches(v)) {
            continue;
        }
        let record = records
            .iter()
            .find(|r| spec.matches(*r))
            .context("missing locked dependency")?;
        let pkg = &record.package_record;
        if !visited.insert(pkg.name.clone()) {
            continue;
        }
        for dep in &pkg.depends {
            pending.push(dep.parse()?);
        }
        for constraint in &pkg.constrains {
            let spec: MatchSpec = constraint.parse()?;
            ensure!(
                !records
                    .iter()
                    .any(|r| spec.name.matches(&r.package_record.name) && !spec.matches(r))
                    && !virtuals
                        .iter()
                        .any(|v| spec.name.matches(&v.name) && !spec.matches(v)),
                "locked constraint not satisfied"
            );
        }
    }
    ensure!(visited.len() == records.len(), "unreachable locked package");
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn target_policy_is_explicit() {
        for (target, expected) in [
            ("linux-64", "__glibc=2.17=0"),
            ("linux-aarch64", "__archspec=1=aarch64"),
            ("osx-arm64", "__archspec=1=arm64"),
            ("osx-64", "__osx=11=0"),
            ("win-64", "__win=10=0"),
        ] {
            assert!(
                assumptions(target.parse().unwrap())
                    .unwrap()
                    .iter()
                    .any(|v| v.to_string() == expected)
            );
        }
        assert!(assumptions(Subdir::NoArch).is_err());
    }
}

pub fn check_local(records: &[RepoDataRecord], channels: &[String]) -> Result<()> {
    use std::path::Path;
    ensure!(channels.len() == 1, "one local channel required");
    let base = Path::new(&channels[0]).canonicalize()?;
    let base_url = url::Url::from_directory_path(&base)
        .map_err(|_| anyhow::anyhow!("invalid local channel"))?;
    for record in records {
        let url = &record.url;
        let path = url
            .to_file_path()
            .map_err(|_| anyhow::anyhow!("expected a local package"))?;
        let filename = record.identifier.to_string();
        let expected = base.join(&record.package_record.subdir).join(&filename);
        ensure!(
            url.query().is_none()
                && url.fragment().is_none()
                && url.username().is_empty()
                && url.password().is_none()
                && record.channel.as_deref().is_some_and(
                    |c| c.trim_end_matches('/') == base_url.as_str().trim_end_matches('/')
                )
                && path == expected
                && path.canonicalize()? == expected
                && path.is_file(),
            "invalid local package source"
        );
        ensure!(
            Some(rattler_digest::compute_file_digest::<rattler_digest::Sha256>(path)?)
                == record.package_record.sha256,
            "local package integrity failure"
        );
    }
    Ok(())
}
